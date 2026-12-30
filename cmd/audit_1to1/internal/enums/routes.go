// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enums

import (
	"cmp"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionids"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
)

// RouteReport is the JSON document of the route half of R-ENUM
// (-scope=enum-routes): every enum of strings or of numbers an action's input
// publishes, nested ones included, held to the values its route declares with
// Grape's `values:` (issue 1882), and every string or number it offers
// without one where a route declares such a set.
//
// The SDK half holds a published enum to the constants client-go declares
// for the field's type, and is blind wherever client-go models the field as a
// plain string: `sort` on `gl.ListOptions` has no constants, so `branch.list`
// could publish asc and desc for a route that takes name_asc, updated_asc and
// updated_desc, and nothing said so. GitLab's own declaration is what a
// request is validated against, so it is the reference this half reads.
type RouteReport struct {
	SchemaVersion int `json:"schema_version"`
	// Requests and Record name the two committed files the join reads, and
	// Release the GitLab the record was taken from.
	Requests string `json:"requests"`
	Record   string `json:"record"`
	Release  string `json:"release"`
	// Findings are the differences no declaration answers, and Declared the
	// ones a declaration answers in full, each with its category, the issue
	// that tracks it and its reason.
	Findings []RouteFinding `json:"findings"`
	Declared []RouteFinding `json:"declared,omitempty"`
	// Stale are declarations that answer no difference.
	Stale []string `json:"stale_declarations"`
	// Unpublished lists the fields an input offers as a free string or number,
	// at the top level or inside an object, whose route declares a finite set
	// of values, where a model has to guess what GitLab takes: each needs the
	// enum or a declaration, and gates like a finding. It holds one whose enum
	// mixes strings and numbers or lists a null as well.
	Unpublished []UnpublishedField `json:"unpublished"`
	// Open lists the ones a declaration keeps open, each with its reason. It
	// is report-only, and -gaps-only drops it.
	Open    []UnpublishedField `json:"declared_open,omitempty"`
	Summary RouteSummary       `json:"summary"`
}

// RouteFinding is one published enum whose values differ from those a route
// it is sent to declares.
type RouteFinding struct {
	Action string `json:"action"`
	Field  string `json:"field"`
	// Route is the route as the live record names it.
	Route string `json:"route"`
	// RouteValues and Offered are the two sets compared, sorted.
	RouteValues []string `json:"route_values"`
	Offered     []string `json:"offered_values"`
	// Missing are values the route takes that the input does not offer, and
	// Extra values the input offers that GitLab refuses with a 400. A value a
	// declaration answers is dropped from both.
	Missing []string `json:"missing_values,omitempty"`
	Extra   []string `json:"extra_values,omitempty"`
	// Declarations are the answers that applied, each as "<category>[ #issue]:
	// <reason>", so a finding answered in part says which part.
	Declarations []string `json:"declarations,omitempty"`
}

// UnpublishedField is one field offered without an enum whose route declares
// a finite set of values, with the reason of the declaration that keeps it
// open when one does.
type UnpublishedField struct {
	Action      string   `json:"action"`
	Field       string   `json:"field"`
	Route       string   `json:"route"`
	RouteValues []string `json:"route_values"`
	Reason      string   `json:"reason,omitempty"`
}

// RouteSummary counts what the parts hold.
type RouteSummary struct {
	// Fields counts the (action, field) pairs whose input publishes a string
	// enum, and the four below partition them by what the routes they are
	// sent to say: held to at least one finite set, declared only with a
	// rule the record cannot list, declared with no values on any route, or
	// not found on any route the action sends.
	Fields      int `json:"fields"`
	Compared    int `json:"fields_compared"`
	RuleOnly    int `json:"fields_with_a_values_rule"`
	Unvalued    int `json:"fields_on_routes_without_values"`
	NotOnRoute  int `json:"fields_not_on_a_route"`
	Findings    int `json:"findings"`
	Declared    int `json:"declared"`
	Stale       int `json:"stale_declarations"`
	Unpublished int `json:"unpublished_fields"`
	Open        int `json:"declared_open_fields"`
}

// clean reports whether the gate passes.
func (s *RouteSummary) clean() bool {
	return s.Findings == 0 && s.Stale == 0 && s.Unpublished == 0
}

// RouteOptions is what a run of the route half needs beyond the tree.
type RouteOptions struct {
	// GapsOnly drops the fields a declaration keeps open, keeping the
	// findings, the declared ones, the unpublished fields and the stale
	// declarations.
	GapsOnly bool
}

// Seams over the three inputs and the declaration tables, each a variable a
// test restores.
var (
	readRequestRecord = actionrequests.ReadRecord
	buildCatalogs     = actionids.Catalogs
	readLiveRecord    = func(root string) (apilive.Document, error) {
		return apilive.Read(filepath.Join(root, apilive.DefaultDir))
	}
	routeDeclarations = func() routeTables {
		return routeTables{values: declaredRouteEnums(), open: declaredOpenFields(), notSent: declaredNotSent()}
	}
)

// RunRoutes builds the route half's report for the repository at root and
// returns it as indented JSON with a trailing newline, together with the
// gate's outcome.
func RunRoutes(root string, opts RouteOptions) (content []byte, clean bool, err error) {
	report, err := buildRouteReport(root, opts)
	if err != nil {
		return nil, false, err
	}
	content, err = marshalIndent(report, "", "  ")
	if err != nil {
		return nil, false, fmt.Errorf("marshal report: %w", err)
	}
	return append(content, '\n'), report.Summary.clean(), nil
}

// buildRouteReport reads the inputs and holds every published enum.
func buildRouteReport(root string, opts RouteOptions) (RouteReport, error) {
	record, err := readRequestRecord(root)
	if err != nil {
		return RouteReport{}, err
	}
	live, err := readLiveRecord(root)
	if err != nil {
		return RouteReport{}, fmt.Errorf("read the live record: %w", err)
	}
	built, err := buildCatalogs()
	if err != nil {
		return RouteReport{}, fmt.Errorf("build the action catalog: %w", err)
	}
	report := judgeRouteEnums(publishedFields(built), record, live.Routes, routeDeclarations())
	report.Requests = actionrequests.RecordPath
	report.Record = filepath.ToSlash(apilive.Path(apilive.DefaultDir))
	report.Release = live.Source.Version
	if opts.GapsOnly {
		report.Open = nil
	}
	return report, nil
}

// publishedField is one property of an action's input schema, with the enum it
// publishes, nil when it publishes none.
type publishedField struct {
	// enum holds the members as the live record writes a route's values, so
	// an integer one is its digits.
	enum []string
	// scalar marks a property that takes a string or a number, or a list of
	// them, the only kinds a route's values are compared with.
	scalar bool
}

// publishedFields reads the input schema of every action the catalogs hold.
//
// A field two catalogs hold publishes the values of both, because a build is
// offered only what it has: GitLab.com alone takes the workday integration, so
// the self-managed catalog leaves it out, and the route lists it. A field
// either one leaves open publishes no set.
func publishedFields(built []*actioncatalog.Catalog) map[string]map[string]publishedField {
	byAction := map[string]map[string]publishedField{}
	for _, catalog := range built {
		for _, action := range catalog.Actions() {
			id := string(action.ID)
			if byAction[id] == nil {
				byAction[id] = map[string]publishedField{}
			}
			for name, field := range inputFields(action.Route.InputSchema) {
				if known, seen := byAction[id][name]; seen {
					field.enum = bothEnums(known.enum, field.enum)
				}
				byAction[id][name] = field
			}
		}
	}
	return byAction
}

// bothEnums returns the values of two enums of one field, sorted and without
// repeats, and nil when either is open.
func bothEnums(a, b []string) []string {
	if a == nil || b == nil {
		return nil
	}
	both := slices.Concat(a, b)
	sort.Strings(both)
	return slices.Compact(both)
}

// inputFields reads the properties of one input schema, those of the objects
// below it included. A list property is read through its items, where a value
// set on a list lives, and a nested one is named as Grape names its param,
// override_params[visibility] or assets[links][link_type], the brackets
// standing for an object and for the objects of a list alike.
func inputFields(schema map[string]any) map[string]publishedField {
	out := map[string]publishedField{}
	collectInputFields(schema, func(name string) string { return name }, out)
	return out
}

// collectInputFields files the properties of one object of an input schema
// under the names nameOf gives them, and those of the objects below it.
func collectInputFields(schema map[string]any, nameOf func(string) string, out map[string]publishedField) {
	props, _ := schema["properties"].(map[string]any)
	for name, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if items, isList := prop["items"].(map[string]any); isList {
			prop = items
		}
		full := nameOf(name)
		out[full] = publishedField{enum: scalarEnum(prop["enum"]), scalar: scalarType(prop)}
		collectInputFields(prop, func(child string) string { return full + "[" + child + "]" }, out)
	}
}

// scalarType reports whether a schema node takes a string or a number.
func scalarType(node map[string]any) bool {
	return slices.Contains([]string{"string", "integer", "number"}, schemaType(node))
}

// schemaType returns a schema node's type, the first one other than null when
// it lists several.
func schemaType(node map[string]any) string {
	var names []string
	switch typed := node["type"].(type) {
	case string:
		return typed
	case []string:
		names = typed
	case []any:
		for _, entry := range typed {
			if name, ok := entry.(string); ok {
				names = append(names, name)
			}
		}
	}
	for _, name := range names {
		if name != "null" {
			return name
		}
	}
	return ""
}

// scalarEnum returns the members of an enum of strings, or of numbers, as the
// live record writes them, sorted and without repeats, and nil for any other
// list: one that mixes the two, or holds a null, is not a set a route's
// values can be compared with. The catalog keeps an enum of integers although
// no client is served one, since a served enum is of strings alone; its
// values reach the client in the description and the handler refuses any other
// ([toolutil.ServableEnum]).
func scalarEnum(raw any) []string {
	var values []string
	kinds := map[string]bool{}
	switch typed := raw.(type) {
	case []string:
		values = slices.Clone(typed)
	case []any:
		for _, entry := range typed {
			value := reflect.ValueOf(entry)
			switch {
			case value.Kind() == reflect.String:
				kinds["string"] = true
			case value.CanInt(), value.CanFloat():
				kinds["number"] = true
			default:
				return nil
			}
			values = append(values, fmt.Sprint(entry))
		}
	}
	if len(values) == 0 || len(kinds) > 1 {
		return nil
	}
	sort.Strings(values)
	return slices.Compact(values)
}

// routeFieldState is what the routes an action sends say of one field, in
// the order a stronger answer replaces a weaker one.
type routeFieldState int

const (
	fieldNotOnRoute routeFieldState = iota
	fieldUnvalued
	fieldRuleOnly
	fieldCompared
)

// judgeRouteEnums holds every published enum of every action, of strings or
// numbers and nested ones included, to the routes it is sent to, and assembles
// the report.
func judgeRouteEnums(fields map[string]map[string]publishedField, record actionrequests.Record, liveRoutes []apilive.Route, tables routeTables) RouteReport {
	report := RouteReport{
		SchemaVersion: shared.SchemaVersion,
		Findings:      []RouteFinding{}, Stale: []string{}, Unpublished: []UnpublishedField{},
	}
	routes := make(map[string]*apilive.Route, len(liveRoutes))
	for index := range liveRoutes {
		routes[apilive.RouteName(&liveRoutes[index])] = &liveRoutes[index]
	}
	usage := newRouteUsage()
	for _, action := range record.Actions {
		inputs, known := fields[action.ID]
		if !known {
			continue
		}
		sent := sentParams(action, routes, tables.notSent, usage)
		for _, name := range sortedKeys(inputs) {
			field := inputs[name]
			if !field.scalar {
				continue
			}
			state := report.holdField(fieldRef{action: action.ID, field: name, published: field}, sent[name], tables, usage)
			if field.enum != nil {
				report.Summary.count(state)
			}
		}
	}
	report.Stale = usage.stale(tables)
	slices.SortFunc(report.Findings, compareRouteFindings)
	slices.SortFunc(report.Declared, compareRouteFindings)
	slices.SortFunc(report.Unpublished, compareUnpublished)
	slices.SortFunc(report.Open, compareUnpublished)
	report.Summary.Findings = len(report.Findings)
	report.Summary.Declared = len(report.Declared)
	report.Summary.Stale = len(report.Stale)
	report.Summary.Unpublished = len(report.Unpublished)
	report.Summary.Open = len(report.Open)
	return report
}

// count files one published enum under what its routes said of it.
func (s *RouteSummary) count(state routeFieldState) {
	s.Fields++
	switch state {
	case fieldCompared:
		s.Compared++
	case fieldRuleOnly:
		s.RuleOnly++
	case fieldUnvalued:
		s.Unvalued++
	default:
		s.NotOnRoute++
	}
}

// sentParam is one param of one REST route an action sends, under the name of
// the input field that fills it.
type sentParam struct {
	route string
	param apilive.Param
}

// sentParams indexes, by input field, the params of every REST route the
// action sends that the record holds. A placeholder is found through the
// field the request record says fills it; any other param by its own name,
// which is how the inputs here spell what GitLab declares. A route a
// not-sent declaration names for a field is left out of that field's list,
// and the declaration is marked used when the route does declare the field
// with values, which is the only case it answers.
func sentParams(action actionrequests.RecordAction, routes map[string]*apilive.Route, notSent map[routeKey]string, usage *routeUsage) map[string][]sentParam {
	byField := map[string][]sentParam{}
	seen := map[string]bool{}
	for _, request := range action.Requests {
		if request.Kind != actionrequests.KindREST || seen[request.Route] {
			continue
		}
		route, ok := routes[request.Route]
		if !ok {
			continue
		}
		seen[request.Route] = true
		for name, param := range route.Params {
			field := name
			if filled, isPlaceholder := request.Placeholders[name]; isPlaceholder {
				field = filled
			}
			key := routeKey{action: action.ID, field: field, route: request.Route}
			if _, declared := notSent[key]; declared {
				usage.notSent[key] = usage.notSent[key] || len(param.Values) > 0
				continue
			}
			byField[field] = append(byField[field], sentParam{route: request.Route, param: param})
		}
	}
	for field := range byField {
		slices.SortFunc(byField[field], func(a, b sentParam) int { return cmp.Compare(a.route, b.route) })
	}
	return byField
}

// fieldRef is one field of one action's input, with what it publishes.
type fieldRef struct {
	action    string
	field     string
	published publishedField
}

// holdField compares one field with every route it is sent to and files what
// it finds: a difference, as declared when declarations answer every value of
// it or as a finding with the values they leave; and, for a field published
// without an enum, each route that declares a finite set, as open when a
// declaration keeps the field so and as unpublished otherwise.
func (r *RouteReport) holdField(ref fieldRef, sent []sentParam, tables routeTables, usage *routeUsage) routeFieldState {
	state := fieldNotOnRoute
	for _, on := range sent {
		if len(on.param.Values) == 0 {
			if on.param.ValuesRule != "" {
				state = max(state, fieldRuleOnly)
			} else {
				state = max(state, fieldUnvalued)
			}
			continue
		}
		state = fieldCompared
		routeValues := slices.Clone(on.param.Values)
		sort.Strings(routeValues)
		routeValues = slices.Compact(routeValues)
		if ref.published.enum == nil {
			unpublished := UnpublishedField{Action: ref.action, Field: ref.field, Route: on.route, RouteValues: routeValues}
			key := valueKey{action: ref.action, field: ref.field, whole: true}
			if reason, isOpen := tables.open[key]; isOpen {
				usage.open[key] = true
				unpublished.Reason = reason
				r.Open = append(r.Open, unpublished)
				continue
			}
			r.Unpublished = append(r.Unpublished, unpublished)
			continue
		}
		finding := RouteFinding{
			Action: ref.action, Field: ref.field, Route: on.route,
			RouteValues: routeValues, Offered: ref.published.enum,
			Missing: difference(routeValues, ref.published.enum),
			Extra:   difference(ref.published.enum, routeValues),
		}
		if len(finding.Missing) == 0 && len(finding.Extra) == 0 {
			continue
		}
		finding.answer(tables.values, usage)
		if len(finding.Missing) == 0 && len(finding.Extra) == 0 {
			r.Declared = append(r.Declared, finding)
			continue
		}
		r.Findings = append(r.Findings, finding)
	}
	return state
}

// answer applies the declarations to a finding: one naming the whole field
// answers every value, and one naming a value answers it in either direction.
// It drops the answered values, records which declarations applied and marks
// them used.
func (f *RouteFinding) answer(declared map[valueKey]routeEnumDeclaration, usage *routeUsage) {
	whole := valueKey{action: f.Action, field: f.Field, whole: true}
	if answer, ok := declared[whole]; ok {
		usage.values[whole] = true
		f.Missing, f.Extra = nil, nil
		f.Declarations = []string{answer.String()}
		return
	}
	applied := map[string]bool{}
	keep := func(values []string) []string {
		var kept []string
		for _, value := range values {
			key := valueKey{action: f.Action, field: f.Field, value: value}
			answer, ok := declared[key]
			if !ok {
				kept = append(kept, value)
				continue
			}
			usage.values[key] = true
			applied[answer.String()] = true
		}
		return kept
	}
	f.Missing, f.Extra = keep(f.Missing), keep(f.Extra)
	if len(applied) > 0 {
		f.Declarations = sortedKeys(applied)
	}
}

// routeUsage records which declarations answered something.
type routeUsage struct {
	values  map[valueKey]bool
	open    map[valueKey]bool
	notSent map[routeKey]bool
}

func newRouteUsage() *routeUsage {
	return &routeUsage{values: map[valueKey]bool{}, open: map[valueKey]bool{}, notSent: map[routeKey]bool{}}
}

// stale names, sorted, every declaration that answered nothing: a value or
// field declaration no difference used, an open one whose field publishes an
// enum or is closed by no route, and a not-sent declaration whose route the
// action does not send, or sends without values for the field.
func (u *routeUsage) stale(tables routeTables) []string {
	stale := []string{}
	for key, answer := range tables.values {
		if !u.values[key] {
			stale = append(stale, fmt.Sprintf("%s (%s): answers no difference between the published enum and its routes' values", key, answer.Category))
		}
	}
	for key := range tables.open {
		if !u.open[key] {
			stale = append(stale, fmt.Sprintf("%s (%s): the input publishes an enum for the field, or no route the action sends closes it", key, categoryOpen))
		}
	}
	for key := range tables.notSent {
		if !u.notSent[key] {
			stale = append(stale, fmt.Sprintf("%s %s %s (%s): the action does not send the route, or the route declares no values for the field", key.action, key.field, key.route, categoryNotSent))
		}
	}
	sort.Strings(stale)
	return stale
}

// String renders a value key the way a stale entry names it.
func (k valueKey) String() string {
	if k.whole {
		return k.action + " " + k.field
	}
	return fmt.Sprintf("%s %s=%q", k.action, k.field, k.value)
}

// String renders the declaration the way a finding lists it.
func (d routeEnumDeclaration) String() string {
	if d.Issue > 0 {
		return fmt.Sprintf("%s #%d: %s", d.Category, d.Issue, d.Reason)
	}
	return d.Category + ": " + d.Reason
}

// compareRouteFindings orders findings by action, field and route.
func compareRouteFindings(a, b RouteFinding) int {
	return cmp.Or(cmp.Compare(a.Action, b.Action), cmp.Compare(a.Field, b.Field), cmp.Compare(a.Route, b.Route))
}

// compareUnpublished orders unpublished and open fields the same way.
func compareUnpublished(a, b UnpublishedField) int {
	return cmp.Or(cmp.Compare(a.Action, b.Action), cmp.Compare(a.Field, b.Field), cmp.Compare(a.Route, b.Route))
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
