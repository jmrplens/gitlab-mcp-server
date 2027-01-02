// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package enums

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/actionrequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// liveRouteOf is a record route mounted under the API prefix.
func liveRouteOf(method, path string, params map[string]apilive.Param) apilive.Route {
	return apilive.Route{Method: method, Path: apilive.EndpointPrefix + path, Params: params}
}

// restRequest is a REST request of the request record, its placeholders
// filled from the fields given as placeholder, field pairs.
func restRequest(route string, placeholders ...string) actionrequests.RecordRequest {
	request := actionrequests.RecordRequest{Kind: actionrequests.KindREST, Route: route}
	for index := 0; index+1 < len(placeholders); index += 2 {
		if request.Placeholders == nil {
			request.Placeholders = map[string]string{}
		}
		request.Placeholders[placeholders[index]] = placeholders[index+1]
	}
	return request
}

// enumField is a published field offering values, and freeText one offering
// none.
func enumField(values ...string) publishedField { return publishedField{enum: values, scalar: true} }

var freeText = publishedField{scalar: true}

// noTables is a run with nothing declared.
var noTables = routeTables{values: map[valueKey]routeEnumDeclaration{}, notSent: map[routeKey]string{}}

// TestInputFields_ReadsTheEnumsOfPropertiesAndListItems verifies what a
// schema publishes: a string enum, sorted and without repeats; an integer
// one, each member as the record writes it, whatever Go type holds it; a list
// through its items; a nullable string by its first other type; and nothing
// for an enum mixing strings and numbers, or holding a null.
func TestInputFields_ReadsTheEnumsOfPropertiesAndListItems(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"sort":     map[string]any{"type": "string", "enum": []any{"desc", "asc", "asc"}},
		"scopes":   map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"b", "a"}}},
		"state":    map[string]any{"type": []any{"null", "string"}, "enum": []any{"opened"}},
		"kind":     map[string]any{"type": []string{"null", "string"}},
		"level":    map[string]any{"type": "integer", "enum": []any{float64(30), 5}},
		"typed":    map[string]any{"type": "integer", "enum": []any{int64(1), int64(0)}},
		"ratio":    map[string]any{"type": "number"},
		"levels":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
		"flag":     map[string]any{"type": "boolean", "enum": []any{true}},
		"mixed":    map[string]any{"type": "string", "enum": []any{"a", float64(1)}},
		"nullable": map[string]any{"type": []any{"null", "integer"}, "enum": []any{1, nil}},
		"search":   map[string]any{"type": "string"},
		"empty":    map[string]any{"type": "string", "enum": []any{}},
		"untyped":  map[string]any{},
		"onlynull": map[string]any{"type": []any{"null", float64(3)}},
		"broken":   "not a schema",
	}}

	got := inputFields(schema)

	want := map[string]publishedField{
		"sort":     {enum: []string{"asc", "desc"}, scalar: true},
		"scopes":   {enum: []string{"a", "b"}, scalar: true},
		"state":    {enum: []string{"opened"}, scalar: true},
		"kind":     {scalar: true},
		"level":    {enum: []string{"30", "5"}, scalar: true},
		"typed":    {enum: []string{"0", "1"}, scalar: true},
		"ratio":    {scalar: true},
		"levels":   {scalar: true},
		"flag":     {},
		"mixed":    {scalar: true},
		"nullable": {scalar: true},
		"search":   {scalar: true},
		"empty":    {scalar: true},
		"untyped":  {},
		"onlynull": {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inputFields =\n %#v\nwant\n %#v", got, want)
	}
	if fields := inputFields(map[string]any{}); len(fields) != 0 {
		t.Errorf("inputFields of a schema without properties = %v, want none", fields)
	}
}

// TestInputFields_NestedProperties_AreNamedAsTheRecordNamesThem verifies that
// the properties of an object, of the objects of a list and of an object
// inside one are each read under the bracketed name Grape declares the param
// by, which is what joins them to their route's values.
func TestInputFields_NestedProperties_AreNamedAsTheRecordNamesThem(t *testing.T) {
	object := func(properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": properties}
	}
	kind := map[string]any{"type": "string", "enum": []any{"image"}}
	level := map[string]any{"type": "integer"}
	schema := object(map[string]any{
		"assets":   object(map[string]any{"links": map[string]any{"type": []any{"null", "array"}, "items": object(map[string]any{"link_type": kind})}}),
		"defaults": object(map[string]any{"level": level}),
	})

	want := map[string]publishedField{
		"assets":                   {},
		"assets[links]":            {},
		"assets[links][link_type]": {enum: []string{"image"}, scalar: true},
		"defaults":                 {},
		"defaults[level]":          {scalar: true},
	}
	if got := inputFields(schema); !reflect.DeepEqual(got, want) {
		t.Errorf("inputFields =\n %#v\nwant\n %#v", got, want)
	}
}

// TestPublishedFields_AnActionOfTwoCatalogs_PublishesWhatEitherDoes verifies
// that a field two catalogs hold publishes the values of both, once each, that
// one either leaves open is open whichever of the two it is, and that a field
// only one holds is read from it.
func TestPublishedFields_AnActionOfTwoCatalogs_PublishesWhatEitherDoes(t *testing.T) {
	closed := func(values ...any) map[string]any { return map[string]any{"type": "string", "enum": values} }
	open := map[string]any{"type": "string"}
	holding := func(properties map[string]any) *actioncatalog.Catalog {
		schema := map[string]any{"properties": properties}
		return catalogWith(t, actioncatalog.Action{ID: "thing.list", Name: "list", Route: toolutil.ActionRoute{InputSchema: schema}})
	}

	got := publishedFields([]*actioncatalog.Catalog{
		holding(map[string]any{"slug": closed("jira", "asana"), "state": open, "scope": closed("all"), "first": closed("a")}),
		holding(map[string]any{"slug": closed("workday", "asana"), "state": closed("opened"), "scope": open, "second": closed("b")}),
	})

	want := map[string]map[string]publishedField{"thing.list": {
		"slug":   {enum: []string{"asana", "jira", "workday"}, scalar: true},
		"state":  {scalar: true},
		"scope":  {scalar: true},
		"first":  {enum: []string{"a"}, scalar: true},
		"second": {enum: []string{"b"}, scalar: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("publishedFields =\n %#v\nwant\n %#v", got, want)
	}
}

// catalogWith is a catalog of one group holding the actions given.
func catalogWith(t *testing.T, actions ...actioncatalog.Action) *actioncatalog.Catalog {
	t.Helper()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_thing"})
	for _, action := range actions {
		group.SetAction(action)
	}
	catalog := actioncatalog.NewCatalog()
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup: %v", err)
	}
	return catalog
}

// judgedRoutes are the routes the cases of
// [TestJudgeRouteEnums_EachShape_IsFiledWhereItBelongs] send to.
func judgedRoutes() []apilive.Route {
	return []apilive.Route{
		liveRouteOf("GET", "/things", map[string]apilive.Param{
			"sort":     {Values: []string{"name_asc", "name_desc"}},
			"state":    {Values: []string{"opened", "closed", "all"}},
			"per_page": {ValuesRule: "1..100"},
			"search":   {Type: "String"},
			"scope":    {Values: []string{"mine", "all"}},
		}),
		liveRouteOf("GET", "/things/:id", map[string]apilive.Param{"id": {Values: []string{"1", "2"}}}),
		liveRouteOf("GET", "/lookup", map[string]apilive.Param{"sort": {Values: []string{"id"}}}),
		liveRouteOf("GET", "/plain", map[string]apilive.Param{"sort": {}}),
		liveRouteOf("POST", "/things", map[string]apilive.Param{
			"filter":        {Type: "Hash"},
			"filter[kind]":  {Values: []string{"b", "a"}},
			"filter[level]": {Values: []string{"10", "20"}},
		}),
	}
}

// TestJudgeRouteEnums_EachShape_IsFiledWhereItBelongs walks the shapes a
// published field and its routes can take, one case each, and holds the
// whole report a case produces.
func TestJudgeRouteEnums_EachShape_IsFiledWhereItBelongs(t *testing.T) {
	routes := judgedRoutes()
	list := func(fields map[string]publishedField) map[string]map[string]publishedField {
		return map[string]map[string]publishedField{"thing.list": fields}
	}
	sending := func(requests ...actionrequests.RecordRequest) actionrequests.Record {
		return actionrequests.Record{Actions: []actionrequests.RecordAction{{ID: "thing.list", Requests: requests}}}
	}
	finding := func(field, route string, routeValues, offered, missing, extra []string, declarations ...string) RouteFinding {
		return RouteFinding{
			Action: "thing.list", Field: field, Route: route, RouteValues: routeValues, Offered: offered,
			Missing: missing, Extra: extra, Declarations: declarations,
		}
	}
	tracked := routeEnumDeclaration{Category: categoryTracked, Issue: 1670, Reason: "ordering"}
	deliberate := routeEnumDeclaration{Category: categoryDeliberate, Reason: "older clients"}

	for _, testCase := range []struct {
		name   string
		fields map[string]map[string]publishedField
		record actionrequests.Record
		tables routeTables
		want   RouteReport
	}{
		{
			name:   "an enum equal to its route's values is compared and files nothing",
			fields: list(map[string]publishedField{"state": enumField("all", "closed", "opened")}),
			record: sending(restRequest("GET /things")),
			tables: noTables,
			want:   RouteReport{Summary: RouteSummary{Fields: 1, Compared: 1}},
		},
		{
			name:   "an enum differing from its route's values is a finding naming both sides",
			fields: list(map[string]publishedField{"sort": enumField("asc", "desc")}),
			record: sending(restRequest("GET /things")),
			tables: noTables,
			want: RouteReport{
				Findings: []RouteFinding{finding("sort", "GET /things", []string{"name_asc", "name_desc"},
					[]string{"asc", "desc"}, []string{"name_asc", "name_desc"}, []string{"asc", "desc"})},
				Summary: RouteSummary{Fields: 1, Compared: 1, Findings: 1},
			},
		},
		{
			name:   "a declaration naming the whole field answers every value",
			fields: list(map[string]publishedField{"sort": enumField("asc", "desc")}),
			record: sending(restRequest("GET /things")),
			tables: routeTables{values: map[valueKey]routeEnumDeclaration{{action: "thing.list", field: "sort", whole: true}: tracked}},
			want: RouteReport{
				Declared: []RouteFinding{finding("sort", "GET /things", []string{"name_asc", "name_desc"},
					[]string{"asc", "desc"}, nil, nil, "tracked #1670: ordering")},
				Summary: RouteSummary{Fields: 1, Compared: 1, Declared: 1},
			},
		},
		{
			name:   "a value declaration answers its value and leaves the rest a finding",
			fields: list(map[string]publishedField{"state": enumField("opened")}),
			record: sending(restRequest("GET /things")),
			tables: routeTables{values: map[valueKey]routeEnumDeclaration{{action: "thing.list", field: "state", value: "all"}: deliberate}},
			want: RouteReport{
				Findings: []RouteFinding{finding("state", "GET /things", []string{"all", "closed", "opened"},
					[]string{"opened"}, []string{"closed"}, nil, "deliberate: older clients")},
				Summary: RouteSummary{Fields: 1, Compared: 1, Findings: 1},
			},
		},
		{
			name:   "value declarations answering every value, in either direction, file it as declared",
			fields: list(map[string]publishedField{"scope": enumField("all", "everyone")}),
			record: sending(restRequest("GET /things")),
			tables: routeTables{values: map[valueKey]routeEnumDeclaration{
				{action: "thing.list", field: "scope", value: "mine"}:     deliberate,
				{action: "thing.list", field: "scope", value: "everyone"}: deliberate,
			}},
			want: RouteReport{
				Declared: []RouteFinding{finding("scope", "GET /things", []string{"all", "mine"},
					[]string{"all", "everyone"}, nil, nil, "deliberate: older clients")},
				Summary: RouteSummary{Fields: 1, Compared: 1, Declared: 1},
			},
		},
		{
			name:   "a free string whose route declares a set is unpublished",
			fields: list(map[string]publishedField{"state": freeText}),
			record: sending(restRequest("GET /things")),
			tables: noTables,
			want: RouteReport{
				Unpublished: []UnpublishedField{{
					Action: "thing.list", Field: "state", Route: "GET /things",
					RouteValues: []string{"all", "closed", "opened"},
				}},
				Summary: RouteSummary{Unpublished: 1},
			},
		},
		{
			name: "a closed field of a nested object, and an integer one, are held like the others",
			fields: list(map[string]publishedField{
				"filter": {}, "filter[kind]": freeText, "filter[level]": enumField("10", "30"),
			}),
			record: sending(restRequest("POST /things")),
			tables: noTables,
			want: RouteReport{
				Unpublished: []UnpublishedField{{
					Action: "thing.list", Field: "filter[kind]", Route: "POST /things", RouteValues: []string{"a", "b"},
				}},
				Findings: []RouteFinding{finding("filter[level]", "POST /things", []string{"10", "20"},
					[]string{"10", "30"}, []string{"20"}, []string{"30"})},
				Summary: RouteSummary{Fields: 1, Compared: 1, Findings: 1, Unpublished: 1},
			},
		},
		{
			name:   "a declaration keeps such a field open, with its reason",
			fields: list(map[string]publishedField{"state": freeText}),
			record: sending(restRequest("GET /things")),
			tables: routeTables{open: map[valueKey]string{{action: "thing.list", field: "state", whole: true}: "aliases"}},
			want: RouteReport{
				Open: []UnpublishedField{{
					Action: "thing.list", Field: "state", Route: "GET /things",
					RouteValues: []string{"all", "closed", "opened"}, Reason: "aliases",
				}},
				Summary: RouteSummary{Open: 1},
			},
		},
		{
			name:   "an open declaration of a field that publishes an enum, or that no route closes, is stale",
			fields: list(map[string]publishedField{"state": enumField("all", "closed", "opened"), "search": freeText}),
			record: sending(restRequest("GET /things")),
			tables: routeTables{open: map[valueKey]string{
				{action: "thing.list", field: "state", whole: true}:  "aliases",
				{action: "thing.list", field: "search", whole: true}: "aliases",
			}},
			want: RouteReport{
				Stale: []string{
					"thing.list search (open): the input publishes an enum for the field, or no route the action sends closes it",
					"thing.list state (open): the input publishes an enum for the field, or no route the action sends closes it",
				},
				Summary: RouteSummary{Fields: 1, Compared: 1, Stale: 2},
			},
		},
		{
			name: "an enum on a rule, on a param without values and on no route is counted apart",
			fields: list(map[string]publishedField{
				"per_page": enumField("20"), "search": enumField("x"), "absent": enumField("y"),
				"flag": {enum: []string{"1"}}, "page": freeText,
			}),
			record: sending(restRequest("GET /things")),
			tables: noTables,
			want:   RouteReport{Summary: RouteSummary{Fields: 3, RuleOnly: 1, Unvalued: 1, NotOnRoute: 1}},
		},
		{
			name:   "a placeholder is held through the field that fills it, and a request is read once",
			fields: list(map[string]publishedField{"thing_id": enumField("1", "2"), "id": enumField("9")}),
			record: sending(restRequest("GET /things/:id", "id", "thing_id"), restRequest("GET /things/:id", "id", "thing_id")),
			tables: noTables,
			want:   RouteReport{Summary: RouteSummary{Fields: 2, Compared: 1, NotOnRoute: 1}},
		},
		{
			name:   "an action the catalogs do not hold, a GraphQL request and an unrecorded route are skipped",
			fields: list(map[string]publishedField{"sort": enumField("asc")}),
			record: actionrequests.Record{Actions: []actionrequests.RecordAction{
				{ID: "thing.gone", Requests: []actionrequests.RecordRequest{restRequest("GET /things")}},
				{ID: "thing.list", Requests: []actionrequests.RecordRequest{
					{Kind: actionrequests.KindGraphQL, Route: "GET /things"}, restRequest("GET /nowhere"),
				}},
			}},
			tables: noTables,
			want:   RouteReport{Summary: RouteSummary{Fields: 1, NotOnRoute: 1}},
		},
		{
			name:   "a not-sent route is left out of the field's comparison",
			fields: list(map[string]publishedField{"sort": enumField("name_asc", "name_desc")}),
			record: sending(restRequest("GET /lookup"), restRequest("GET /things")),
			tables: routeTables{notSent: map[routeKey]string{{action: "thing.list", field: "sort", route: "GET /lookup"}: "a lookup"}},
			want:   RouteReport{Summary: RouteSummary{Fields: 1, Compared: 1}},
		},
		{
			name:   "declarations answering nothing are stale, each named with its category",
			fields: list(map[string]publishedField{"sort": enumField("x")}),
			record: sending(restRequest("GET /plain")),
			tables: routeTables{
				values: map[valueKey]routeEnumDeclaration{
					{action: "thing.list", field: "state", whole: true}: tracked,
					{action: "thing.list", field: "sort", value: "id"}:  deliberate,
				},
				notSent: map[routeKey]string{
					{action: "thing.list", field: "sort", route: "GET /plain"}:  "declares no values",
					{action: "thing.list", field: "sort", route: "GET /absent"}: "not sent",
				},
			},
			want: RouteReport{
				Stale: []string{
					"thing.list sort GET /absent (not-sent): the action does not send the route, or the route declares no values for the field",
					"thing.list sort GET /plain (not-sent): the action does not send the route, or the route declares no values for the field",
					`thing.list sort="id" (deliberate): answers no difference between the published enum and its routes' values`,
					"thing.list state (tracked): answers no difference between the published enum and its routes' values",
				},
				Summary: RouteSummary{Fields: 1, NotOnRoute: 1, Stale: 4},
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := judgeRouteEnums(testCase.fields, testCase.record, routes, testCase.tables)

			want := testCase.want
			want.SchemaVersion = got.SchemaVersion
			if want.Findings == nil {
				want.Findings = []RouteFinding{}
			}
			if want.Stale == nil {
				want.Stale = []string{}
			}
			if want.Unpublished == nil {
				want.Unpublished = []UnpublishedField{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("judgeRouteEnums =\n %+v\nwant\n %+v", got, want)
			}
		})
	}
}

// TestJudgeRouteEnums_AnEnumWiderThanItsRoute_IsAFinding verifies that an enum
// offering a value its route does not take is a finding although it misses
// none of the route's own.
func TestJudgeRouteEnums_AnEnumWiderThanItsRoute_IsAFinding(t *testing.T) {
	fields := map[string]map[string]publishedField{"thing.list": {"scope": enumField("all", "everyone", "mine")}}
	record := actionrequests.Record{Actions: []actionrequests.RecordAction{
		{ID: "thing.list", Requests: []actionrequests.RecordRequest{restRequest("GET /things")}},
	}}
	want := []RouteFinding{{
		Action: "thing.list", Field: "scope", Route: "GET /things", RouteValues: []string{"all", "mine"},
		Offered: []string{"all", "everyone", "mine"}, Extra: []string{"everyone"},
	}}
	got := judgeRouteEnums(fields, record, judgedRoutes(), noTables)
	if !reflect.DeepEqual(got.Findings, want) {
		t.Errorf("findings = %+v, want %+v", got.Findings, want)
	}
	if got.Summary != (RouteSummary{Fields: 1, Compared: 1, Findings: 1}) {
		t.Errorf("summary = %+v, want the one field compared and found", got.Summary)
	}
}

// TestJudgeRouteEnums_TwoParamsFilledByOneField_KeepTheNotSentDeclaration
// verifies that a not-sent declaration is used when any param its field fills
// on the route carries values. One field can fill a placeholder that lists
// none and a param that lists some, and a route's params are read in no fixed
// order, so the run is repeated: were the last one read the one that decides,
// about half of the runs would call the declaration stale.
func TestJudgeRouteEnums_TwoParamsFilledByOneField_KeepTheNotSentDeclaration(t *testing.T) {
	routes := []apilive.Route{
		liveRouteOf("GET", "/stages/:id", map[string]apilive.Param{"id": {Type: "String"}, "stage": {Values: []string{"build", "test"}}}),
	}
	fields := map[string]map[string]publishedField{"stage.get": {"stage": enumField("build")}}
	record := actionrequests.Record{Actions: []actionrequests.RecordAction{
		{ID: "stage.get", Requests: []actionrequests.RecordRequest{restRequest("GET /stages/:id", "id", "stage")}},
	}}
	tables := routeTables{notSent: map[routeKey]string{{action: "stage.get", field: "stage", route: "GET /stages/:id"}: "the name alone"}}

	// sequential: one input judged again, since the order of its params is the map's
	for range 64 {
		if got := judgeRouteEnums(fields, record, routes, tables); len(got.Stale) != 0 {
			t.Fatalf("stale = %q, want the declaration used by the param that carries values", got.Stale)
		}
	}
}

// TestRouteSummary_Clean_FailsOnEachKindItCounts verifies the gate is failed by
// a finding, by a stale declaration and by an unpublished field, each on its
// own, and by nothing a declaration answered.
func TestRouteSummary_Clean_FailsOnEachKindItCounts(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		summary RouteSummary
		want    bool
	}{
		{name: "only answered fields", summary: RouteSummary{Fields: 3, Compared: 2, Declared: 1, Open: 1}, want: true},
		{name: "a finding", summary: RouteSummary{Findings: 1}},
		{name: "a stale declaration", summary: RouteSummary{Stale: 1}},
		{name: "an unpublished field", summary: RouteSummary{Unpublished: 1}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.summary.clean(); got != testCase.want {
				t.Errorf("clean() of %+v = %t, want %t", testCase.summary, got, testCase.want)
			}
		})
	}
}

// TestJudgeRouteEnums_SeveralFindings_AreSortedByActionFieldAndRoute
// verifies the order a report lists its findings and its unpublished fields
// in, whatever order the record holds the actions in.
func TestJudgeRouteEnums_SeveralFindings_AreSortedByActionFieldAndRoute(t *testing.T) {
	routes := []apilive.Route{
		liveRouteOf("GET", "/a", map[string]apilive.Param{"sort": {Values: []string{"id"}}, "state": {Values: []string{"x"}}}),
		liveRouteOf("GET", "/b", map[string]apilive.Param{"sort": {Values: []string{"id"}}, "state": {Values: []string{"x"}}}),
	}
	fields := map[string]map[string]publishedField{
		"b.list": {"sort": enumField("asc"), "state": freeText},
		"a.list": {"sort": enumField("asc"), "state": freeText},
	}
	record := actionrequests.Record{Actions: []actionrequests.RecordAction{
		{ID: "b.list", Requests: []actionrequests.RecordRequest{restRequest("GET /b"), restRequest("GET /a")}},
		{ID: "a.list", Requests: []actionrequests.RecordRequest{restRequest("GET /b"), restRequest("GET /a")}},
	}}

	got := judgeRouteEnums(fields, record, routes, noTables)

	var order []string
	for _, finding := range got.Findings {
		order = append(order, finding.Action+" "+finding.Route)
	}
	for _, field := range got.Unpublished {
		order = append(order, field.Action+" "+field.Route+" unpublished")
	}
	want := []string{
		"a.list GET /a", "a.list GET /b", "b.list GET /a", "b.list GET /b",
		"a.list GET /a unpublished", "a.list GET /b unpublished", "b.list GET /a unpublished", "b.list GET /b unpublished",
	}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("order = %q, want %q", order, want)
	}
}

// TestRouteDeclarations_EveryEntry_IsWellFormed holds the committed tables
// to their shape: a tracked entry names its issue, a deliberate or offered
// one names a value and no issue, an open one names a whole field, a not-sent
// one names a route, and every entry has a reason.
func TestRouteDeclarations_EveryEntry_IsWellFormed(t *testing.T) {
	tables := routeDeclarations()
	if len(tables.values) == 0 {
		t.Fatal("the committed tables hold no value declarations")
	}
	for key, answer := range tables.values {
		t.Run(key.String(), func(t *testing.T) {
			if answer.Reason == "" {
				t.Error("the declaration gives no reason")
			}
			switch answer.Category {
			case categoryTracked:
				if answer.Issue <= 0 {
					t.Error("a tracked declaration names no issue")
				}
			case categoryDeliberate, categoryOffered:
				if answer.Issue != 0 || key.whole {
					t.Errorf("a declaration of a value names issue %d or the whole field (%v)", answer.Issue, key.whole)
				}
			default:
				t.Errorf("category %q is none of the table's", answer.Category)
			}
		})
	}
	for key, reason := range tables.open {
		if reason == "" || !key.whole || key.value != "" {
			t.Errorf("open %+v: reason %q, want a reason and a whole field", key, reason)
		}
	}
	for key, reason := range tables.notSent {
		if reason == "" || !strings.HasPrefix(key.route, "GET /") {
			t.Errorf("not-sent %+v: reason %q, want a reason and a GET route", key, reason)
		}
	}
}

// TestRouteEnumDeclaration_String_NamesTheIssueOnlyWhenThereIsOne verifies
// how a finding lists the declarations that answered it.
func TestRouteEnumDeclaration_String_NamesTheIssueOnlyWhenThereIsOne(t *testing.T) {
	for _, testCase := range []struct {
		answer routeEnumDeclaration
		want   string
	}{
		{answer: routeEnumDeclaration{Category: categoryTracked, Issue: 1670, Reason: "r"}, want: "tracked #1670: r"},
		{answer: routeEnumDeclaration{Category: categoryDeliberate, Reason: "r"}, want: "deliberate: r"},
	} {
		t.Run(testCase.want, func(t *testing.T) {
			if got := testCase.answer.String(); got != testCase.want {
				t.Errorf("String() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// useRouteFixtures points every seam of RunRoutes at a fixture holding one
// finding, one declared difference, one unpublished field and one a
// declaration keeps open.
func useRouteFixtures(t *testing.T) {
	t.Helper()
	originals := struct {
		record   func(string) (actionrequests.Record, error)
		catalogs func() ([]*actioncatalog.Catalog, error)
		live     func(string) (apilive.Document, error)
		tables   func() routeTables
	}{readRequestRecord, buildCatalogs, readLiveRecord, routeDeclarations}
	t.Cleanup(func() {
		readRequestRecord, buildCatalogs, readLiveRecord, routeDeclarations =
			originals.record, originals.catalogs, originals.live, originals.tables
	})
	readRequestRecord = func(string) (actionrequests.Record, error) {
		return actionrequests.Record{Actions: []actionrequests.RecordAction{
			{ID: "thing.list", Requests: []actionrequests.RecordRequest{restRequest("GET /things")}},
		}}, nil
	}
	schema := map[string]any{"properties": map[string]any{
		"sort":  map[string]any{"type": "string", "enum": []any{"asc"}},
		"state": map[string]any{"type": "string", "enum": []any{"open"}},
		"scope": map[string]any{"type": "string"},
		"kind":  map[string]any{"type": "string"},
	}}
	buildCatalogs = func() ([]*actioncatalog.Catalog, error) {
		return []*actioncatalog.Catalog{catalogWith(t, actioncatalog.Action{
			ID: "thing.list", Name: "list", Route: toolutil.ActionRoute{InputSchema: schema},
		})}, nil
	}
	readLiveRecord = func(string) (apilive.Document, error) {
		return apilive.Document{Source: apilive.Source{Version: "19.6.1-ee"}, Routes: []apilive.Route{
			liveRouteOf("GET", "/things", map[string]apilive.Param{
				"sort": {Values: []string{"id"}}, "state": {Values: []string{"opened"}}, "scope": {Values: []string{"all"}},
				"kind": {Values: []string{"bug"}},
			}),
		}}, nil
	}
	routeDeclarations = func() routeTables {
		return routeTables{
			values: map[valueKey]routeEnumDeclaration{
				{action: "thing.list", field: "state", whole: true}: {Category: categoryTracked, Issue: 1, Reason: "fixture"},
			},
			open: map[valueKey]string{{action: "thing.list", field: "kind", whole: true}: "fixture"},
		}
	}
}

// TestRunRoutes_AFixture_ReportsWhatTheGateDecides verifies the document
// RunRoutes writes and the outcome it returns, with and without -gaps-only,
// which drops the fields kept open and never the unpublished one, since that
// one gates.
func TestRunRoutes_AFixture_ReportsWhatTheGateDecides(t *testing.T) {
	useRouteFixtures(t)
	for _, testCase := range []struct {
		name     string
		opts     RouteOptions
		wantOpen int
	}{
		{name: "the whole report lists the field kept open", opts: RouteOptions{}, wantOpen: 1},
		{name: "-gaps-only drops it", opts: RouteOptions{GapsOnly: true}, wantOpen: 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			content, clean, err := RunRoutes(t.TempDir(), testCase.opts)
			if err != nil {
				t.Fatalf("RunRoutes: %v", err)
			}
			if clean {
				t.Error("RunRoutes = clean, want the finding to fail the gate")
			}
			var report RouteReport
			if err = json.Unmarshal(content, &report); err != nil {
				t.Fatalf("decode the report: %v", err)
			}
			if report.Release != "19.6.1-ee" || report.Requests != actionrequests.RecordPath ||
				report.Record != "docs/development/gitlab-api-live.json" {
				t.Errorf("report names release %q, requests %q and record %q", report.Release, report.Requests, report.Record)
			}
			if report.Summary.Findings != 1 || report.Summary.Declared != 1 || report.Summary.Open != 1 || len(report.Unpublished) != 1 || len(report.Open) != testCase.wantOpen {
				t.Errorf("summary %+v with %d unpublished and %d open, want one finding, one declared, one unpublished and %d open",
					report.Summary, len(report.Unpublished), len(report.Open), testCase.wantOpen)
			}
			if !strings.HasSuffix(string(content), "}\n") {
				t.Error("the report does not end with a newline")
			}
		})
	}
}

// TestRunRoutes_EveryDifferenceAnswered_PassesOnlyWithNoClosedFieldLeftFree
// verifies that a run with nothing left unanswered returns clean, and that one
// closed field an input leaves free, with no declaration, is enough to fail
// it: the gate the class went without until the 145 of GitLab 19.7 were
// published.
func TestRunRoutes_EveryDifferenceAnswered_PassesOnlyWithNoClosedFieldLeftFree(t *testing.T) {
	answered := map[valueKey]routeEnumDeclaration{
		{action: "thing.list", field: "state", whole: true}: {Category: categoryTracked, Issue: 1, Reason: "fixture"},
		{action: "thing.list", field: "sort", whole: true}:  {Category: categoryTracked, Issue: 1, Reason: "fixture"},
	}
	kind := valueKey{action: "thing.list", field: "kind", whole: true}
	scope := valueKey{action: "thing.list", field: "scope", whole: true}
	for _, testCase := range []struct {
		name string
		open map[valueKey]string
		want bool
	}{
		{name: "both free fields are declared open", open: map[valueKey]string{kind: "fixture", scope: "fixture"}, want: true},
		{name: "one is not", open: map[valueKey]string{kind: "fixture"}, want: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			useRouteFixtures(t)
			routeDeclarations = func() routeTables { return routeTables{values: answered, open: testCase.open} }

			if _, clean, err := RunRoutes(t.TempDir(), RouteOptions{}); err != nil || clean != testCase.want {
				t.Errorf("RunRoutes = clean %v, error %v; want clean %v", clean, err, testCase.want)
			}
		})
	}
}

// TestRunRoutes_AnInputItCannotRead_IsAnError verifies that each seam's
// failure ends the run with an error naming what it could not read.
func TestRunRoutes_AnInputItCannotRead_IsAnError(t *testing.T) {
	boom := errors.New("boom")
	for _, testCase := range []struct {
		name     string
		sabotage func()
		want     string
	}{
		{name: "the request record", sabotage: func() {
			readRequestRecord = func(string) (actionrequests.Record, error) { return actionrequests.Record{}, boom }
		}, want: "boom"},
		{name: "the live record", sabotage: func() {
			readLiveRecord = func(string) (apilive.Document, error) { return apilive.Document{}, boom }
		}, want: "read the live record: boom"},
		{name: "the catalog", sabotage: func() {
			buildCatalogs = func() ([]*actioncatalog.Catalog, error) { return nil, boom }
		}, want: "build the action catalog: boom"},
		{name: "the report", sabotage: func() {
			original := marshalIndent
			t.Cleanup(func() { marshalIndent = original })
			marshalIndent = func(any, string, string) ([]byte, error) { return nil, boom }
		}, want: "marshal report: boom"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			useRouteFixtures(t)
			testCase.sabotage()

			content, clean, err := RunRoutes(t.TempDir(), RouteOptions{})

			if err == nil || err.Error() != testCase.want || content != nil || clean {
				t.Errorf("RunRoutes = %q, %v, %v; want the error %q", content, clean, err, testCase.want)
			}
		})
	}
}

// TestReadLiveRecord_ReadsTheCommittedRecord verifies the default seam reads
// the record the repository commits, at the schema this build reads.
func TestReadLiveRecord_ReadsTheCommittedRecord(t *testing.T) {
	doc, err := readLiveRecord("../../../..")
	if err != nil {
		t.Fatalf("readLiveRecord: %v", err)
	}
	if doc.ValuedParams() == 0 {
		t.Error("the committed record declares no values: at all")
	}
}
