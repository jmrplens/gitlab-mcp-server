// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/routes"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
)

// coverSDL is a GraphQL schema with one argument of a field and one input
// field for a declaration to name.
const coverSDL = `
type Query { widgets(after: String): String }
type Mutation { createWidget(input: CreateWidgetInput!): String }
input CreateWidgetInput { title: String! color: String }
`

// coverSchema loads the stand-in schema.
func coverSchema(t *testing.T) *ast.Schema {
	t.Helper()
	schema, err := graphqlschema.Load([]byte(coverSDL))
	if err != nil {
		t.Fatalf("load the stand-in schema: %v", err)
	}
	return schema
}

// The stand-in's covered routes.
const (
	coverCreate = "POST /groups/:id/widgets"
	coverList   = "GET /groups/:id/widgets"
)

// coverFixture is a list and a create an action each does over GraphQL, with
// a param of every kind: offered by its name, offered under another, taken by
// GraphQL alone and by REST alone, a container, a path param and the
// attribute of an uploaded file.
func coverFixture(t *testing.T) coverInput {
	t.Helper()
	field := func(names ...string) map[string]any {
		properties := map[string]any{}
		for _, name := range names {
			properties[name] = map[string]any{"type": "string"}
		}
		return map[string]any{"properties": properties}
	}
	return coverInput{
		covers: []routes.Cover{
			{Route: coverCreate, Actions: []string{"widget.create"}},
			{Route: coverList, Actions: []string{"widget.list"}},
		},
		routes: map[string]*apilive.Route{
			coverCreate: {Path: "/api/:version/groups/:id/widgets", Params: map[string]apilive.Param{
				"id": param("String"), "title": param("String"), "features": param("Hash"),
				"features[color]": param("String"), "features[size]": param("Integer"), "created_at": param("DateTime"),
				"file": param(apilive.WorkhorseFile), "file.sha256": param("String"),
			}},
			coverList: {Path: "/api/:version/groups/:id/widgets", Params: map[string]apilive.Param{
				"id": param("String"), "cursor": param("String"), "name": param("String"), "fields": param("String"),
			}},
		},
		schemas: map[string]map[string]any{
			"widget.create": field("title", "size", "file"),
			"widget.list":   field("label"),
			"widget.other":  field("archived"),
		},
		aliases: map[string]map[string]string{"widget.list": {"name": "label"}},
		schema:  coverSchema(t),
	}
}

// coverRow builds one declaration with a reason.
func coverRow(category, route, param, names string) coverDeclaration {
	return coverDeclaration{Category: category, Route: route, Param: param, Names: names, Reason: "the stand-in's"}
}

// TestJudgeCovers_TheStandInTree_HoldsEachParamToAnInputOrADeclaration
// verifies the judgement: a param an input offers, by its name or through an
// alias, is counted and no more, a container is judged through its members, a
// path param and a file's attribute are not judged, and every other param is
// a finding until a declaration answers it, after which it carries the
// declaration's category, names and reason.
func TestJudgeCovers_TheStandInTree_HoldsEachParamToAnInputOrADeclaration(t *testing.T) {
	in := coverFixture(t)
	report, problems := judgeCovers(in)
	want := CoverReport{
		Summary: CoverSummary{Routes: 2, Params: 8, Offered: 3, NotOffered: 5, Declared: map[string]int{}},
		Findings: []CoverFinding{
			{Route: coverCreate, Param: "created_at", Type: "DateTime", Actions: []string{"widget.create"}},
			{Route: coverCreate, Param: "features[color]", Type: "String", Actions: []string{"widget.create"}},
			{Route: coverCreate, Param: "features[size]", Type: "Integer", Actions: []string{"widget.create"}},
			{Route: coverList, Param: "cursor", Type: "String", Actions: []string{"widget.list"}},
			{Route: coverList, Param: "fields", Type: "String", Actions: []string{"widget.list"}},
		},
	}
	if !reflect.DeepEqual(report, want) || len(problems) != 0 {
		t.Errorf("judgeCovers with no declaration = %+v, %q; want %+v and no problem", report, problems, want)
	}

	in.declarations = []coverDeclaration{
		coverRow(coverRESTOnly, coverCreate, "created_at", "CreateWidgetInput.createdAt"),
		coverRow(coverOfferedAs, coverCreate, "features[size]", "size"),
		coverRow(coverNotOfferedYet, "POST /*/:id/widgets", "features", "CreateWidgetInput.color"),
		coverRow(coverNotOfferedYet, coverList, "cursor", "Query.widgets(after)"),
		coverRow(coverNotApplied, coverList, "fields", ""),
	}
	report, problems = judgeCovers(in)
	declared := make([]string, 0, len(report.Declared))
	for _, finding := range report.Declared {
		declared = append(declared, strings.Join([]string{finding.Route, finding.Param, finding.Category, finding.Names, finding.Reason}, " | "))
	}
	wantDeclared := []string{
		coverCreate + " | created_at | rest-only | CreateWidgetInput.createdAt | the stand-in's",
		coverCreate + " | features[color] | not-offered-yet | CreateWidgetInput.color | the stand-in's",
		coverCreate + " | features[size] | offered-as | size | the stand-in's",
		coverList + " | cursor | not-offered-yet | Query.widgets(after) | the stand-in's",
		coverList + " | fields | declared-not-applied |  | the stand-in's",
	}
	wantCounts := map[string]int{coverRESTOnly: 1, coverNotOfferedYet: 2, coverOfferedAs: 1, coverNotApplied: 1}
	if !slices.Equal(declared, wantDeclared) || !maps.Equal(report.Summary.Declared, wantCounts) {
		t.Errorf("declared = %q by category %v, want %q by %v", declared, report.Summary.Declared, wantDeclared, wantCounts)
	}
	if len(report.Findings) != 0 || report.Summary.NotOffered != 0 || len(problems) != 0 {
		t.Errorf("findings = %v (counted %d), problems = %q; want every param answered and every declaration holding", report.Findings, report.Summary.NotOffered, problems)
	}
}

// TestJudgeCovers_ADeclarationThatDescribesNothing_IsNamed verifies every way
// a declaration fails the gate, one per case: a category the table does not
// define, no reason, no finding answered, an input field that does not exist
// on the route's action or on the one it names, an argument the schema gained
// or never could have, one it lacks, and a name nothing reads.
func TestJudgeCovers_ADeclarationThatDescribesNothing_IsNamed(t *testing.T) {
	unexplained := coverRow(coverNotApplied, coverList, "fields", "")
	unexplained.Reason = " "
	cases := []struct {
		name string
		row  coverDeclaration
		want string
	}{
		{"unknown category", coverRow("wont-fix", coverList, "fields", ""), "names no category this table defines"},
		{"no reason", unexplained, "gives no reason"},
		{"offered now", coverRow(coverNotApplied, coverCreate, "title", ""), "answers no finding"},
		{"another param of the same start", coverRow(coverNotApplied, coverList, "field", ""), "answers no finding"},
		{"another route", coverRow(coverNotApplied, coverCreate, "fields", ""), "answers no finding"},
		{"no field named", coverRow(coverOfferedAs, coverList, "fields", ""), `no input of widget.list has the field ""`},
		{"a field no input has", coverRow(coverOfferedAs, coverList, "fields", "size"), `no input of widget.list has the field "size"`},
		{"a field another action lacks", coverRow(coverOfferedAs, coverList, "fields", "widget.other size"), `no input of widget.other has the field "size"`},
		{"a field another action has", coverRow(coverOfferedAs, coverList, "fields", "widget.other archived"), ""},
		{"an argument the schema has", coverRow(coverRESTOnly, coverCreate, "created_at", "CreateWidgetInput.color"), `the release schema has "CreateWidgetInput.color" now, so an input can offer the param`},
		{"a type the schema lacks", coverRow(coverRESTOnly, coverCreate, "created_at", "MakeWidgetInput.createdAt"), `the release schema has nothing "MakeWidgetInput.createdAt" could belong to`},
		{"a field the schema lacks", coverRow(coverRESTOnly, coverList, "cursor", "Query.gadgets(page)"), `the release schema has nothing "Query.gadgets(page)" could belong to`},
		{"an argument the field lacks", coverRow(coverRESTOnly, coverList, "cursor", "Query.widgets(page)"), ""},
		{"an argument the schema lacks", coverRow(coverNotOfferedYet, coverList, "cursor", "Query.widgets(page)"), `the release schema has no "Query.widgets(page)"`},
		{"a name nothing reads", coverRow(coverNotApplied, coverList, "fields", "Query.widgets(after)"), `names "Query.widgets(after)", which nothing reads`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := coverFixture(t)
			in.declarations = []coverDeclaration{tc.row}
			_, problems := judgeCovers(in)
			var want []string
			if tc.want != "" {
				want = []string{"graphql " + tc.row.Route + " " + tc.row.Param + " (" + tc.row.Category + "): " + tc.want}
			}
			if !slices.Equal(problems, want) {
				t.Errorf("problems = %q, want %q", problems, want)
			}
		})
	}
}

// TestJudgeCovers_OneDeclarationOnSeveralRoutes_IsNamedOnce verifies a
// declaration whose check fails on each route it answers is one problem, and
// that problems are sorted.
func TestJudgeCovers_OneDeclarationOnSeveralRoutes_IsNamedOnce(t *testing.T) {
	in := coverFixture(t)
	in.declarations = []coverDeclaration{
		coverRow(coverNotOfferedYet, coverCreate, "features", "CreateWidgetInput.weight"),
		coverRow(coverNotApplied, coverCreate, "created_at", "x"),
	}
	_, problems := judgeCovers(in)
	want := []string{
		"graphql " + coverCreate + ` created_at (declared-not-applied): names "x", which nothing reads`,
		"graphql " + coverCreate + ` features (not-offered-yet): the release schema has no "CreateWidgetInput.weight"`,
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

// TestRun_ARouteAnsweredOverGraphQL_ReachesTheReportAndTheGate runs the scope
// on the stand-in tree with a route an action answers over GraphQL: a param
// no input offers fails the gate and is listed, its declaration passes it and
// is left out of a gaps-only report, and a declaration that answers nothing
// is stale beside the others of the scope.
func TestRun_ARouteAnsweredOverGraphQL_ReachesTheReportAndTheGate(t *testing.T) {
	const covered = "PUT /projects/:id/widgets/avatar"
	useFixtures(t, false)
	graphqlCovers = func(string) ([]routes.Cover, error) {
		return []routes.Cover{{Route: covered, Actions: []string{"widget.avatar"}}}, nil
	}
	report := runFixture(t, Options{})
	before := report.Summary.Stale
	if len(report.OverGraphQL.Findings) == 0 || report.Summary.GraphQLNotOffered != len(report.OverGraphQL.Findings) {
		t.Fatalf("over GraphQL = %+v, counted %d; want the params no input offers", report.OverGraphQL, report.Summary.GraphQLNotOffered)
	}
	coverTable = func() []coverDeclaration {
		rows := []coverDeclaration{coverRow(coverNotApplied, covered, "nothing", "")}
		for _, finding := range report.OverGraphQL.Findings {
			rows = append(rows, coverRow(coverNotApplied, covered, finding.Param, ""))
		}
		return rows
	}
	for _, gapsOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole report", true: "gaps only"}[gapsOnly], func(t *testing.T) {
			answered := runFixture(t, Options{GapsOnly: gapsOnly})
			if answered.Summary.GraphQLNotOffered != 0 || (len(answered.OverGraphQL.Declared) == 0) != gapsOnly {
				t.Errorf("over GraphQL = %+v, want every finding declared, and listed unless gaps only", answered.OverGraphQL)
			}
			if answered.Summary.Stale != before+1 || !slices.Contains(answered.Stale, "graphql "+covered+" nothing (declared-not-applied): answers no finding") {
				t.Errorf("stale = %q, want the declaration that answers nothing among them", answered.Stale)
			}
		})
	}
}

// runFixture runs the scope on whatever tree the seams point at.
func runFixture(t *testing.T, opts Options) Report {
	t.Helper()
	content, _, err := Run("root", opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return decode(t, content)
}

// TestCoverDeclarations_EveryRow_IsWrittenForOneParamOfOneRoute verifies the
// table holds no row twice, since the second would answer nothing.
func TestCoverDeclarations_EveryRow_IsWrittenForOneParamOfOneRoute(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range coverDeclarations() {
		if key := row.Route + " " + row.Param; seen[key] {
			t.Errorf("%s is declared twice", key)
		} else {
			seen[key] = true
		}
	}
	if len(seen) == 0 {
		t.Error("the table is empty")
	}
}

// TestRun_Repository_HoldsTheParamsOfTheRoutesAnsweredOverGraphQL pins what
// the check was written for on the repository's own tree: the comment of the
// three vulnerability state changes and the internal of a new epic note, the
// gaps nothing reported, are offered, so neither a finding nor a declaration
// names them, and the gaps still open are declared as such, by the argument
// that carries each.
func TestRun_Repository_HoldsTheParamsOfTheRoutesAnsweredOverGraphQL(t *testing.T) {
	report := repositoryReport(t)
	declared := map[string]CoverFinding{}
	for _, finding := range report.OverGraphQL.Declared {
		declared[finding.Route+" "+finding.Param] = finding
	}
	for _, offered := range []string{
		"POST /vulnerabilities/:id/confirm comment", "POST /vulnerabilities/:id/resolve comment", "POST /vulnerabilities/:id/revert comment",
		"POST /groups/:id/epics/:noteable_id/notes internal",
	} {
		t.Run(offered, func(t *testing.T) {
			if finding, held := declared[offered]; held {
				t.Errorf("%s is declared %+v, want an input offering it", offered, finding)
			}
		})
	}
	for param, argument := range map[string]string{
		"GET /projects/:id/-/work_items custom_field[custom_field_id]":                      "Namespace.workItems(customField)",
		"GET /groups/:id/-/work_items not[label_name]":                                      "Namespace.workItems(not)",
		"PATCH /namespaces/:id/-/work_items/:work_item_iid features[progress][start_value]": "WorkItemUpdateInput.progressWidget",
	} {
		t.Run(param, func(t *testing.T) {
			if finding := declared[param]; finding.Category != coverNotOfferedYet || finding.Names != argument {
				t.Errorf("%s = %+v, want it declared %s by %s", param, finding, coverNotOfferedYet, argument)
			}
		})
	}
}
