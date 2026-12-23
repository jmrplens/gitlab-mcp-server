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
		coverRow(coverNotOfferedYet, "POST /*/:id/widgets", "features", "CreateWidgetInput.color").holding(1),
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
// or never could have, one it lacks, a gap an input closed under another
// name, a container that holds another number of params than the row says, and
// a name nothing reads.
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
		{
			"a gap an input closed", coverRow(coverNotOfferedYet, coverCreate, "features[size]", "CreateWidgetInput.color"),
			`the input of widget.create has the field "size" now: declare the param offered-as it, or say in another category what the field is`,
		},
		{"a gap no input closed", coverRow(coverNotOfferedYet, coverCreate, "features[color]", "CreateWidgetInput.color"), ""},
		{
			"a container that gained a param", coverRow(coverNotApplied, coverCreate, "features", "").holding(1),
			"written for a container of 1, and answers 2 on " + coverCreate + ": read which params came or went before changing the count",
		},
		{
			"a param that became a container", coverRow(coverNotApplied, coverCreate, "features", ""),
			"written for a container of 0, and answers 2 on " + coverCreate + ": read which params came or went before changing the count",
		},
		{
			"a container that is one param", coverRow(coverNotApplied, coverList, "fields", "").holding(2),
			"written for a container of 2, and answers 0 on " + coverList + ": read which params came or went before changing the count",
		},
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

// TestClosedUnder_TheNamesAnInputCouldGiveTheParam verifies the names a gap is
// looked for under among an input's fields: the end of the param, alone and
// with what it sits under, each container it sits under, and the argument
// that carries it. The body's own features is no name for a widget, the bare
// name of a negated, alternative or relative filter is the plain filter, and
// a container an input has as an object is judged through its members.
func TestClosedUnder_TheNamesAnInputCouldGiveTheParam(t *testing.T) {
	text := map[string]any{"type": "string"}
	object := func(member string) map[string]any {
		return map[string]any{"type": "object", "properties": map[string]any{member: text}}
	}
	cases := []struct {
		name, param, argument, field string
		node                         map[string]any
		want                         string
	}{
		{"the last name", "features[notes][discussion_locked]", "", "discussion_locked", text, "discussion_locked"},
		{"the last two", "features[award_emoji][name]", "", "award_emoji_name", text, "award_emoji_name"},
		{"every name", "timeframe[start]", "", "timeframe_start", text, "timeframe_start"},
		{"the container", "status[name]", "", "status", text, "status"},
		{"a container in the middle", "features[time_tracking][timelog][summary]", "", "time_tracking", text, "time_tracking"},
		{"the argument", "due_date_is_fixed", "WorkItemWidgetStartAndDueDateUpdateInput.isFixed", "is_fixed", text, "is_fixed"},
		{"the argument of a field", "activity_filter", "WorkItemWidgetNotes.discussions(filter)", "filter", text, "filter"},
		{"the widget's argument", "features[agent_plan][content]", "WorkItemUpdateInput.agentPlanWidget", "agent_plan_widget", text, "agent_plan_widget"},
		{"the body's features", "features[notes][discussion_locked]", "", "features", text, ""},
		{"features that hold nothing", "features", "WorkItemUpdateInput.notesWidget", "notes_widget", text, "notes_widget"},
		{"a negated filter's own name", "not[author_username]", "Namespace.workItems(not)", "author_username", text, ""},
		{"an alternative filter's own name", "or[label_names]", "Namespace.workItems(or)", "label_names", text, ""},
		{"a relative date's plain filter", "relative_date_filters[closed_after][unit]", "Namespace.workItems(relativeDateFilters)", "closed_after", text, ""},
		{"a negated filter as one field", "not[author_username]", "Namespace.workItems(not)", "not", text, "not"},
		{"a container with other members", "status[name]", "Namespace.workItems(status)", "status", object("id"), ""},
		{"a list with other members", "features[custom_fields][text_value]", "", "custom_fields", map[string]any{"type": "array", "items": object("custom_field_id")}, ""},
		{"nothing of the name", "features[notes][discussion_locked]", "WorkItemUpdateInput.notesWidget", "notes_url", text, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			properties := map[string]any{tc.field: tc.node}
			if got := closedUnder(properties, tc.param, tc.argument); got != tc.want {
				t.Errorf("closedUnder(%s, %s) with the field %s = %q, want %q", tc.param, tc.argument, tc.field, got, tc.want)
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
		coverRow(coverNotOfferedYet, coverCreate, "features", "CreateWidgetInput.weight").holding(2),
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

// TestJudgeCovers_AContainerARouteLostWhole_IsMiscountedThere verifies a
// declaration on a container is held to its count on every route it is
// written for, the one where it answers nothing included: an input that offers
// every member there, or a record without them, leaves the declaration used by
// the other routes, so nothing else would say it. A declaration that names the
// param itself has no count to hold and is written for a route that may lack
// it.
func TestJudgeCovers_AContainerARouteLostWhole_IsMiscountedThere(t *testing.T) {
	const everyScope, projectCreate = "POST /*/:id/widgets", "POST /projects/:id/widgets"
	in := coverFixture(t)
	in.covers = append(in.covers, routes.Cover{Route: projectCreate, Actions: []string{"widget.create"}})
	in.routes[projectCreate] = &apilive.Route{Path: "/api/:version/projects/:id/widgets", Params: map[string]apilive.Param{
		"id": param("String"), "title": param("String"),
	}}
	in.declarations = []coverDeclaration{
		coverRow(coverNotApplied, everyScope, "features", "").holding(2),
		coverRow(coverNotApplied, everyScope, "created_at", ""),
	}
	_, problems := judgeCovers(in)
	want := []string{"graphql " + everyScope + " features (declared-not-applied): written for a container of 2, and answers 0 on " +
		projectCreate + ": read which params came or went before changing the count"}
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
// three vulnerability state changes, the internal of a new epic note, the
// filters of the work item list, the sort of an epic's notes and threads and
// the state of its children, the gaps nothing reported, are offered, so
// neither a finding nor a declaration names them. What an epic's notes and
// threads are narrowed by is offered as filter, which its declaration names.
func TestRun_Repository_HoldsTheParamsOfTheRoutesAnsweredOverGraphQL(t *testing.T) {
	report := repositoryReport(t)
	declared := map[string]CoverFinding{}
	for _, finding := range report.OverGraphQL.Declared {
		declared[finding.Route+" "+finding.Param] = finding
	}
	for _, offered := range []string{
		"POST /vulnerabilities/:id/confirm comment", "POST /vulnerabilities/:id/resolve comment", "POST /vulnerabilities/:id/revert comment",
		"POST /groups/:id/epics/:noteable_id/notes internal",
		"GET /projects/:id/-/work_items custom_field[custom_field_id]", "GET /groups/:id/-/work_items not[label_name]",
		routeEpicNotes + " sort", routeWorkItemNotes + " sort", routeWorkItemThreads + " sort", routeWorkItemChildren + " state",
	} {
		t.Run(offered, func(t *testing.T) {
			if finding, held := declared[offered]; held {
				t.Errorf("%s is declared %+v, want an input offering it", offered, finding)
			}
		})
	}
	for _, route := range []string{routeEpicNotes, routeWorkItemNotes, routeWorkItemThreads} {
		param := route + " activity_filter"
		t.Run(param, func(t *testing.T) {
			if finding := declared[param]; finding.Category != coverOfferedAs || finding.Names != "filter" {
				t.Errorf("%s = %+v, want it declared %s filter", param, finding, coverOfferedAs)
			}
		})
	}
}
