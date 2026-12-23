// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/routes"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// The categories of a declaration on a param of a route an action answers
// over GraphQL. Three of them name something that is looked up in the
// catalog or in the release's GraphQL schema, so a declaration fails the gate
// when what it says stops being so.
const (
	// coverOfferedAs is a param an input offers under another name, whose
	// Names is the input field that carries it. The old name of a param an
	// input offers is one.
	coverOfferedAs = "offered-as"
	// coverRESTOnly is a param the GraphQL operation has no argument for,
	// whose Names is the argument that would carry it and that the schema
	// lacks: the declaration goes stale the day GitLab adds it.
	coverRESTOnly = "rest-only"
	// coverNotOfferedYet is a param GraphQL takes and no input offers, a gap
	// of this server rather than a decision, whose Names is the argument
	// that carries it. It goes stale once an input offers the param, by its
	// own name or by one [closedUnder] looks for.
	coverNotOfferedYet = "not-offered-yet"
	// coverNotApplied is a param GitLab drops or refuses on the route, or
	// that shapes or pages the REST answer alone, so the action has nothing
	// to offer.
	coverNotApplied = "declared-not-applied"
)

// coverChecks says, for each category, what is wrong with the Names of a
// declaration on a finding it answers, empty when nothing is.
var coverChecks = map[string]func(d coverDeclaration, in coverInput, finding CoverFinding) string{
	coverOfferedAs:     missingField,
	coverRESTOnly:      presentArgument,
	coverNotOfferedYet: closedGap,
	coverNotApplied:    unreadName,
}

// coverDeclaration answers a param that routes an action does the work of
// over GraphQL declare and no input of the action offers by its name.
type coverDeclaration struct {
	// Route is the route as the report names it, a segment of "*" standing
	// for any one segment.
	Route string
	// Param is the param as the live record spells it, or a container, which
	// answers for every param under it.
	Param    string
	Category string
	// Names is the input field that carries the param, preceded by the
	// action that has it when that is not one of the route's
	// ("group.epic_discussion_resolve resolved"), or the element of the
	// GraphQL schema that does or would: "Type.field", or
	// "Type.field(argument)" for an argument of a field.
	Names  string
	Reason string
	// Holds is how many params of each route a declaration on a container
	// answers, and zero for one that names the param itself. A param GitLab
	// adds to the container then fails the gate until somebody reads it,
	// rather than taking the reason of the ones that were there.
	Holds int
}

// holding is the declaration of a container that holds count params of each
// route it is on.
func (d coverDeclaration) holding(count int) coverDeclaration {
	d.Holds = count
	return d
}

// label names the declaration in a report.
func (d coverDeclaration) label() string {
	return fmt.Sprintf("graphql %s %s (%s)", d.Route, d.Param, d.Category)
}

// answers reports whether the declaration is on a finding's route and on its
// param or a container of it.
func (d coverDeclaration) answers(finding CoverFinding) bool {
	return routeMatches(d.Route, finding.Route) && (d.Param == finding.Param || strings.HasPrefix(finding.Param, d.Param+"["))
}

// CoverFinding is one param of a route an action answers over GraphQL that no
// input of the action offers by its name.
type CoverFinding struct {
	Route string `json:"route"`
	Param string `json:"param"`
	Type  string `json:"type,omitempty"`
	// Actions are the actions that do the route's operation.
	Actions []string `json:"actions"`
	// Category, Names and Reason are the declaration's, when one answers it.
	Category string `json:"category,omitempty"`
	Names    string `json:"names,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// CoverSummary counts what holding the GraphQL covers found.
type CoverSummary struct {
	// Routes are the routes an action answers over GraphQL, Params the params
	// they declare, path params and containers left out, and Offered the ones
	// an input of the action offers by name.
	Routes  int `json:"routes"`
	Params  int `json:"params_judged"`
	Offered int `json:"params_offered"`
	// NotOffered counts the findings no declaration answers, and Declared,
	// by category, the ones one does.
	NotOffered int            `json:"not_offered"`
	Declared   map[string]int `json:"declared"`
}

// CoverReport is the part of the report about the routes no action sends
// whose operation an action does over GraphQL.
type CoverReport struct {
	Summary  CoverSummary   `json:"summary"`
	Findings []CoverFinding `json:"findings"`
	Declared []CoverFinding `json:"declared,omitempty"`
}

// coverInput is everything holding the GraphQL covers reads.
type coverInput struct {
	covers       []routes.Cover
	routes       map[string]*apilive.Route
	schemas      map[string]map[string]any
	aliases      map[string]map[string]string
	schema       *ast.Schema
	declarations []coverDeclaration
}

// judgeCovers holds every param of every route an action answers over GraphQL
// to the inputs of the actions that answer it, and returns the report with
// what is wrong with the declarations. No request of such a route exists, so
// what is compared is the offer alone.
func judgeCovers(in coverInput) (report CoverReport, problems []string) {
	report = CoverReport{Findings: []CoverFinding{}}
	report.Summary.Routes = len(in.covers)
	report.Summary.Declared = map[string]int{}
	used := make([]bool, len(in.declarations))
	for _, cover := range in.covers {
		// The declarations on a container the route is written for, and the ones
		// that answer a param of it, each with how many of a container's it
		// answers.
		held := containersOn(in.declarations, cover.Route)
		route := in.routes[cover.Route]
		offer := offerer{schemas: in.schemas, aliases: in.aliases, actions: cover.Actions}
		for _, param := range leafParams(route) {
			report.Summary.Params++
			if offer.offers(param) {
				report.Summary.Offered++
				continue
			}
			finding := CoverFinding{Route: cover.Route, Param: param, Type: route.Params[param].Type, Actions: cover.Actions}
			index := slices.IndexFunc(in.declarations, func(d coverDeclaration) bool { return d.answers(finding) })
			if index < 0 {
				report.Findings = append(report.Findings, finding)
				continue
			}
			used[index] = true
			declaration := in.declarations[index]
			held[index] += declaration.membersIn(param)
			if check, known := coverChecks[declaration.Category]; known {
				if problem := check(declaration, in, finding); problem != "" {
					problems = append(problems, declaration.label()+": "+problem)
				}
			}
			finding.Category, finding.Names, finding.Reason = declaration.Category, declaration.Names, declaration.Reason
			report.Declared = append(report.Declared, finding)
			report.Summary.Declared[declaration.Category]++
		}
		problems = append(problems, miscounted(in.declarations, held, cover.Route)...)
	}
	report.Summary.NotOffered = len(report.Findings)
	for index, declaration := range in.declarations {
		if problem := coverProblem(declaration, used[index]); problem != "" {
			problems = append(problems, declaration.label()+": "+problem)
		}
	}
	slices.Sort(problems)
	return report, slices.Compact(problems)
}

// membersIn is what a param a declaration answers adds to the count of the
// container it names: one for a member, none for the param it names itself.
func (d coverDeclaration) membersIn(param string) int {
	if param == d.Param {
		return 0
	}
	return 1
}

// containersOn starts the count of every declaration on a container that is
// written for a route, by its index, so one that answers no param there is
// miscounted rather than passed over.
func containersOn(declarations []coverDeclaration, route string) map[int]int {
	held := map[int]int{}
	for index, d := range declarations {
		if d.Holds > 0 && routeMatches(d.Route, route) {
			held[index] = 0
		}
	}
	return held
}

// miscounted says which declarations answer another number of a container's
// params on a route than they were written for. held has the count of every
// one [containersOn] starts and of every other that answers a param there.
func miscounted(declarations []coverDeclaration, held map[int]int, route string) []string {
	var problems []string
	for index, count := range held {
		if declaration := declarations[index]; count != declaration.Holds {
			problems = append(problems, fmt.Sprintf("%s: written for a container of %d, and answers %d on %s: read which params came or went before changing the count",
				declaration.label(), declaration.Holds, count, route))
		}
	}
	return problems
}

// leafParams names, sorted, the params of a route that hold no other: a
// container is judged through its members, since one of them offered or
// missing says nothing of the rest. A path param and an attribute Workhorse
// fills are left out.
func leafParams(route *apilive.Route) []string {
	skipped := pathParams(route.Path)
	containers := map[string]bool{}
	for name := range route.Params {
		containers[declaredParent(route.Params, skipped, name)] = true
	}
	var leaves []string
	for _, name := range sortedKeys(route.Params) {
		if !skipped[name] && !containers[name] && !workhorseAttribute(route.Params, name) {
			leaves = append(leaves, name)
		}
	}
	return leaves
}

// coverProblem says why one declaration fails the gate whatever its Names
// hold, and is empty for one that does not.
func coverProblem(d coverDeclaration, used bool) string {
	if _, known := coverChecks[d.Category]; !known {
		return "names no category this table defines"
	}
	if strings.TrimSpace(d.Reason) == "" {
		return "gives no reason"
	}
	if !used {
		return "answers no finding"
	}
	return ""
}

// missingField says that no input of the actions, or of the one Names opens
// with, has the field a declaration says carries the param.
func missingField(d coverDeclaration, in coverInput, finding CoverFinding) string {
	actions, field := finding.Actions, d.Names
	if action, own, named := strings.Cut(d.Names, " "); named {
		actions, field = []string{action}, own
	}
	if offer := (offerer{schemas: in.schemas, actions: actions}); !offer.offers(field) {
		return fmt.Sprintf("no input of %s has the field %q", strings.Join(actions, ", "), field)
	}
	return ""
}

// presentArgument says that the schema has the argument a declaration says
// it lacks, or nothing the argument could belong to.
func presentArgument(d coverDeclaration, in coverInput, _ CoverFinding) string {
	owner, found := schemaElement(in.schema, d.Names)
	if !owner {
		return fmt.Sprintf("the release schema has nothing %q could belong to", d.Names)
	}
	if found {
		return fmt.Sprintf("the release schema has %q now, so an input can offer the param", d.Names)
	}
	return ""
}

// closedGap says that the schema lacks the argument a declaration says carries
// the param no input offers, or that an input has a field that looks to be it.
func closedGap(d coverDeclaration, in coverInput, finding CoverFinding) string {
	if _, found := schemaElement(in.schema, d.Names); !found {
		return fmt.Sprintf("the release schema has no %q", d.Names)
	}
	for _, action := range finding.Actions {
		if field := closedUnder(schemaProperties(in.schemas[action]), finding.Param, d.Names); field != "" {
			return fmt.Sprintf("the input of %s has the field %q now: declare the param offered-as it, or say in another category what the field is", action, field)
		}
	}
	return ""
}

// unreadName says that a declaration whose category looks nothing up names
// something.
func unreadName(d coverDeclaration, _ coverInput, _ CoverFinding) string {
	if d.Names != "" {
		return fmt.Sprintf("names %q, which nothing reads", d.Names)
	}
	return ""
}

// schemaElement looks up "Type.field" or "Type.field(argument)" in a schema.
// owner says whether what the last name would belong to exists, the type or
// the field, and found whether the element itself does.
func schemaElement(schema *ast.Schema, name string) (owner, found bool) {
	typeName, rest, _ := strings.Cut(name, ".")
	definition := schema.Types[typeName]
	if definition == nil {
		return false, false
	}
	fieldName, argument, isArgument := strings.Cut(strings.TrimSuffix(rest, ")"), "(")
	field := definition.Fields.ForName(fieldName)
	if !isArgument {
		return true, field != nil
	}
	if field == nil {
		return false, false
	}
	return true, field.Arguments.ForName(argument) != nil
}
