// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
)

// response is what a test says one endpoint answers with, written the way a
// reader of the test wants to see it rather than the way the record stores it.
//
// The record keeps the answer in an entity and the endpoint in a route, and a
// fixture that spelled both would say the same thing twice; recordIn builds the
// pair, inventing an entity name where a test does not need one.
type response struct {
	// Response is the keys the endpoint sends. An endpoint with none is one
	// the record gives no entity, which is a case in its own right.
	Response []string
	// Nested is, per key carrying an object, the keys that object sends.
	Nested map[string][]string
	// Entity names the entity, for a test whose subject is the name itself:
	// a declaration keyed on it, or two routes that must share one.
	Entity string
	// Conditions gate a field of this response, by field name. A field with
	// none is one GitLab always sends.
	Conditions map[string][]apilive.Condition
	// Params are the parameter names the route declares, each optional. page
	// and per_page are what says whether GitLab pages the endpoint, and a
	// param GitLab lets a caller leave out is what the always-sent rule judges
	// an unconditionally written field against.
	Params []string
	// ParamsRequired are declared the same way and marked required, which is
	// what makes writing them on every call correct rather than a finding.
	ParamsRequired []string
	// Keyset are the places the route's code reaches a keyset paginator,
	// which is what says GitLab can page it by keyset.
	Keyset []apilive.KeysetSite
}

// recordIn writes a live GitLab record a test can join against, from a map of
// endpoints to what each answers with.
//
// The key is "METHOD /path" in either spelling a test finds natural, with or
// without the /api/v4 prefix a caller writes; the record's own mount prefix is
// what actually goes on disk.
func recordIn(t *testing.T, operations map[string]response) string {
	t.Helper()
	root := t.TempDir()
	if err := apilive.Write(filepath.Join(root, apilive.DefaultDir), fixtureDocument(operations)); err != nil {
		t.Fatalf("prepare the record: %v", err)
	}
	return root
}

// fixtureDocument builds the record a fixture describes, in memory, so a test
// that only needs the two views of it never writes a file.
func fixtureDocument(operations map[string]response) apilive.Document {
	doc := apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Source:        apilive.Source{Image: "gitlab/gitlab-ee:test", Version: "19.3.1-ee", RetrievedAt: "2026-09-09", SHA256: "abc"},
		Entities:      map[string]apilive.Entity{},
		Features:      map[string]string{"repository_mirrors": apilive.TierPremium},
	}
	for key, answer := range operations {
		method, path, found := strings.Cut(key, " ")
		if !found {
			continue
		}
		route := apilive.Route{Method: method, Path: apilive.EndpointPrefix + trimAPIPrefix(path), Keyset: answer.Keyset}
		for _, name := range answer.Params {
			if route.Params == nil {
				route.Params = map[string]apilive.Param{}
			}
			route.Params[name] = apilive.Param{Type: "String"}
		}
		for _, name := range answer.ParamsRequired {
			if route.Params == nil {
				route.Params = map[string]apilive.Param{}
			}
			route.Params[name] = apilive.Param{Required: true, Type: "String"}
		}
		if len(answer.Response) > 0 || answer.Entity != "" {
			route.Entity = answer.Entity
			if route.Entity == "" {
				route.Entity = "API::Entities::" + entityFixtureName(key)
			}
			doc.Entities[route.Entity] = fixtureEntity(route.Entity, answer, doc.Entities)
		}
		doc.Routes = append(doc.Routes, route)
	}
	sort.Slice(doc.Routes, func(i, j int) bool {
		if doc.Routes[i].Path != doc.Routes[j].Path {
			return doc.Routes[i].Path < doc.Routes[j].Path
		}
		return doc.Routes[i].Method < doc.Routes[j].Method
	})
	doc.Source.Entities = len(doc.Entities)
	doc.Source.Routes = len(doc.Routes)
	doc.Source.Fields = doc.FieldCount()
	doc.Source.Features = len(doc.Features)
	return doc
}

// fixtureRecord is the two views of one fixture the checks take: the endpoint
// index and the conditions, both read off the same entities, which is the
// property the port bought and a test should not be able to break.
func fixtureRecord(operations map[string]response) (*operationIndex, *conditionIndex) {
	doc := fixtureDocument(operations)
	return newOperationIndex(doc), newConditionIndex(doc)
}

// typedCheckOf runs the type grain against a fixture.
func typedCheckOf(root string, operations map[string]response, published []publishedType) TypedShapeCheck {
	index, conditions := fixtureRecord(operations)
	return typedShapeCheck(root, index, conditions, published)
}

// fixtureEntity turns one fixture answer into the entity that renders it,
// writing a child entity for each key carrying an object.
func fixtureEntity(parent string, answer response, entities map[string]apilive.Entity) apilive.Entity {
	entity := apilive.Entity{}
	for _, name := range answer.Response {
		field := apilive.Field{Name: name, Conditions: answer.Conditions[name]}
		if under, nested := answer.Nested[name]; nested {
			// Named after the parent as well as the property: two endpoints
			// that share a shape each write their own child, and a name from
			// the property alone would have the second overwrite the first,
			// which is the very union the shape index is being tested for.
			child := parent + "::" + strings.ToUpper(name[:1]) + name[1:] + "Fixture"
			fields := make([]apilive.Field, 0, len(under))
			for _, key := range under {
				fields = append(fields, apilive.Field{Name: key})
			}
			entities[child] = apilive.Entity{Fields: fields}
			field.Using = child
		}
		entity.Fields = append(entity.Fields, field)
	}
	return entity
}

// entityFixtureName invents a stable entity name from an endpoint key, so a
// fixture that does not care what the entity is called does not have to say.
func entityFixtureName(key string) string {
	var out strings.Builder
	upper := true
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			if upper {
				out.WriteString(strings.ToUpper(string(r)))
				upper = false
				continue
			}
			out.WriteRune(r)
		default:
			upper = true
		}
	}
	return out.String()
}

// trimAPIPrefix accepts a fixture path written the way GitLab's documentation
// spells it, with the mount prefix and braced placeholders, and returns the
// path Grape holds.
//
// The conversion is a fixture convenience and lives only here: the record's own
// routes already spell a placeholder `:id`, which is why the production reader
// has no such translation to do.
func trimAPIPrefix(path string) string {
	for _, prefix := range []string{"/api/v4", "/api"} {
		if trimmed, found := strings.CutPrefix(path, prefix); found {
			path = trimmed
			break
		}
	}
	if path == "" {
		return "/"
	}
	var out strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] != '{' {
			out.WriteByte(path[i])
			continue
		}
		end := strings.IndexByte(path[i:], '}')
		if end < 0 {
			out.WriteString(path[i:])
			break
		}
		out.WriteByte(':')
		out.WriteString(path[i+1 : i+end])
		i += end
	}
	return out.String()
}

// TestShapeCheck_JoinsOurSpellingToGitLabs verifies the three ways an endpoint
// can be looked up, because the join decides everything downstream: a row that
// does not match contributes no names, and a package whose rows all miss would
// have every field of its output reported as one GitLab does not send.
func TestShapeCheck_JoinsOurSpellingToGitLabs(t *testing.T) {
	root := recordIn(t, map[string]response{
		"GET /api/v4/projects/{id}/issues/{issue_iid}": {Response: []string{"iid", "state", "title"}},
		"GET /api/v4/projects/{id}/files/*file_path":   {Response: []string{"path"}},
		"GET /api/v4/version":                          {Response: []string{"revision", "version"}},
	})

	cases := []struct {
		name    string
		row     requestinventory.Row
		quality string
		literal string
	}{
		{
			name:    "the same path with the same placeholder names",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/version"},
			quality: "exact",
		},
		{
			name:    "our placeholder names differ from GitLab's",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/:project_id/issues/:issue_id"},
			quality: "exact",
		},
		{
			name:    "a fixture value stands where an identifier belongs",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/myproject/issues/:issue_id"},
			quality: "loose",
			literal: "myproject",
		},
		{
			name:    "an endpoint the document does not carry",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/:project_id/nowhere"},
			quality: "unmatched",
		},
		{
			name:    "a splat holds what we recorded",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/:project_id/files/a/b.txt"},
			quality: "across",
		},
		{
			name:    "two fixture values on a route with no splat",
			row:     requestinventory.Row{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/myproject/issues/first"},
			quality: "unmatched",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			check := shapeCheck(root, []requestinventory.Row{testCase.row}, nil)

			if !check.Ran {
				t.Fatal("shapeCheck() did not run against a record it should have read")
			}
			got := map[string]int{"exact": check.Join.Exact, "loose": check.Join.Loose, "across": check.Join.Across, "unmatched": check.Join.Unmatched}
			if got[testCase.quality] != 1 {
				t.Errorf("join = %+v, want one %s match", check.Join, testCase.quality)
			}
			switch {
			case testCase.literal == "" && len(check.Untemplated) > 0:
				t.Errorf("reported %q as untemplated for a match that needed no literal", check.Untemplated[0].Segment)
			case testCase.literal != "" && (len(check.Untemplated) != 1 || check.Untemplated[0].Segment != testCase.literal):
				t.Errorf("untemplated = %+v, want the one segment %q", check.Untemplated, testCase.literal)
			}
		})
	}
}

// TestShapeCheck_APublishedFieldNoEndpointSends_IsReported verifies the finding
// this whole comparison exists for, which is
// https://github.com/jmrplens/gitlab-mcp-server/issues/580 in miniature: a type
// publishing fields GitLab's own document does not list for any endpoint the
// package calls.
func TestShapeCheck_APublishedFieldNoEndpointSends_IsReported(t *testing.T) {
	root := recordIn(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{iid}/approvals": {
			Response: []string{"approved", "approved_by", "user_can_approve", "user_has_approved"},
		},
	})
	rows := []requestinventory.Row{{
		Package: "internal/tools/mrapprovals", Kind: "rest", Method: "GET",
		Path: "/projects/:project_id/merge_requests/:merge_request_id/approvals",
	}}
	published := []publishedType{{
		Package: "internal/tools/mrapprovals",
		Name:    "ConfigOutput",
		Fields:  []string{"approved", "approved_by", "id", "state", "title"},
	}}

	check := shapeCheck(root, rows, published)

	if len(check.Unpublished) != 3 {
		t.Fatalf("reported %d field(s), want the three GitLab does not send: %+v", len(check.Unpublished), check.Unpublished)
	}
	var names []string
	for _, field := range check.Unpublished {
		names = append(names, field.Field)
		if field.Endpoints != 1 {
			t.Errorf("%s says %d endpoints were searched, want 1", field.Field, field.Endpoints)
		}
	}
	if strings.Join(names, ",") != "id,state,title" {
		t.Errorf("unpublished = %v, want id, state and title", names)
	}
}

// TestShapeCheck_APackageWhoseEndpointsDeclareNothing_IsNotJudged verifies the
// silence that keeps the check honest. GitLab's document names no response
// schema for 553 of its operations, and an empty union means it does not say
// rather than that it sends nothing: reporting against one would call every
// field of that package's output a field GitLab never sends.
func TestShapeCheck_APackageWhoseEndpointsDeclareNothing_IsNotJudged(t *testing.T) {
	root := recordIn(t, map[string]response{
		"DELETE /api/v4/projects/{id}/silent": {},
	})
	rows := []requestinventory.Row{{Package: "internal/tools/quiet", Kind: "rest", Method: "DELETE", Path: "/projects/:project_id/silent"}}
	published := []publishedType{{Package: "internal/tools/quiet", Name: "Output", Fields: []string{"anything"}}}

	check := shapeCheck(root, rows, published)

	if len(check.Unpublished) != 0 {
		t.Errorf("reported %+v against an endpoint whose response the document does not describe", check.Unpublished)
	}
}

// TestShapeCheck_AnEndpointWithNoDescribedResponse_IsNotCountedAsSearched
// verifies that the count a finding carries means one thing at both grains. An
// operation the document leaves without a response contributes no names to the
// union, so counting it would say the field was looked for in two responses
// where the record holds one, and a reader weighing the finding would credit it
// with evidence that was never there.
func TestShapeCheck_AnEndpointWithNoDescribedResponse_IsNotCountedAsSearched(t *testing.T) {
	root := recordIn(t, map[string]response{
		"GET /api/v4/projects/{id}/thing":    {Response: []string{"described"}},
		"DELETE /api/v4/projects/{id}/thing": {},
	})
	rows := []requestinventory.Row{
		{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/:project_id/thing"},
		{Package: "p", Kind: "rest", Method: "DELETE", Path: "/projects/:project_id/thing"},
	}
	published := []publishedType{
		{Package: "p", Name: "Output", Fields: []string{"described", "invented"}},
		// An inner type is nobody's response and is held to none.
		{Package: "p", Name: "RowOutput", Fields: []string{"invented_too"}, Inner: true},
	}

	check := shapeCheck(root, rows, published)

	if check.Join.Exact != 2 {
		t.Fatalf("join = %+v, want both rows matched", check.Join)
	}
	if len(check.Unpublished) != 1 || check.Unpublished[0].Endpoints != 1 || check.Unpublished[0].Field != "invented" {
		t.Errorf("unpublished = %+v, want the one field of the top-level type held against the one described response", check.Unpublished)
	}
}

// TestShapeCheck_GraphQLRows_AreNotJoined verifies that a GraphQL row is left
// alone. The record describes the REST API, so a GraphQL request has no
// operation there and counting it as unmatched would report a miss that is only
// about looking in the wrong document.
func TestShapeCheck_GraphQLRows_AreNotJoined(t *testing.T) {
	root := recordIn(t, map[string]response{"GET /api/v4/version": {Response: []string{"version"}}})
	rows := []requestinventory.Row{{Package: "internal/tools/epics", Kind: "graphql", Method: "POST", Path: "/graphql", Operation: "query"}}

	check := shapeCheck(root, rows, nil)

	if check.Join.RESTRows != 0 || check.Join.Unmatched != 0 {
		t.Errorf("join = %+v, want a GraphQL row counted nowhere", check.Join)
	}
}

// TestShapeCheck_NoRecord_DoesNotRun verifies the one way this check is
// skipped. A missing record is a repository that has not generated one yet, and
// the scope around this must keep working rather than fail for a reason
// unrelated to what it audits.
func TestShapeCheck_NoRecord_DoesNotRun(t *testing.T) {
	check := shapeCheck(t.TempDir(), []requestinventory.Row{{Kind: "rest", Method: "GET", Path: "/version"}}, nil)

	if check.Ran {
		t.Error("shapeCheck() ran without a record to read")
	}
	if len(check.Unpublished) != 0 || check.Join.RESTRows != 0 {
		t.Errorf("check = %+v, want nothing reported", check)
	}
}

// TestShapeCheck_TwoOperationsShareAShape_UnionTheirResponses verifies that a
// shape carrying two operations contributes both their fields. Taking one
// arbitrarily would report the other's fields as unpublished, which is a
// finding about the lookup rather than about GitLab.
func TestShapeCheck_TwoOperationsShareAShape_UnionTheirResponses(t *testing.T) {
	root := recordIn(t, map[string]response{
		"GET /api/v4/groups/{id}/thing":    {Response: []string{"from_groups"}},
		"GET /api/v4/groups/{name}/thing":  {Response: []string{"from_name"}},
		"GET /api/v4/projects/{id}/absent": {},
	})
	rows := []requestinventory.Row{{Package: "p", Kind: "rest", Method: "GET", Path: "/groups/:group_id/thing"}}
	published := []publishedType{{Package: "p", Name: "Output", Fields: []string{"from_groups", "from_name", "invented"}}}

	check := shapeCheck(root, rows, published)

	if len(check.Unpublished) != 1 || check.Unpublished[0].Field != "invented" {
		t.Errorf("unpublished = %+v, want only the field neither operation declares", check.Unpublished)
	}
}

// TestShapeCheck_TheJoinCountsWhatItRead verifies the three figures a reader
// weighs a finding against, since none of them is implied by the findings
// themselves.
//
// How many REST rows there were says how much of the inventory the comparison
// could see at all. How often each literal segment stood where an identifier
// belongs says which fixture value is worth teaching the recorder about, so the
// most frequent has to come first and two of equal weight have to fall into
// some fixed order or two runs over one inventory disagree.
func TestShapeCheck_TheJoinCountsWhatItRead(t *testing.T) {
	root := recordIn(t, map[string]response{
		"GET /api/v4/projects/{id}/issues": {Response: []string{"iid"}},
	})
	rows := []requestinventory.Row{
		{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/myproject/issues"},
		{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/myproject/issues"},
		{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/zebra/issues"},
		{Package: "p", Kind: "rest", Method: "GET", Path: "/projects/apple/issues"},
	}

	check := shapeCheck(root, rows, nil)

	if check.Join.RESTRows != 4 || check.Join.Loose != 4 {
		t.Errorf("join = %+v, want all four rows counted and matched loosely", check.Join)
	}
	got := make([]string, 0, len(check.Untemplated))
	for _, segment := range check.Untemplated {
		got = append(got, fmt.Sprintf("%s=%d", segment.Segment, segment.Count))
	}
	want := []string{"myproject=2", "apple=1", "zebra=1"}
	if !slices.Equal(got, want) {
		t.Errorf("untemplated = %v, want %v: most frequent first, then alphabetical", got, want)
	}
}

// TestOperationIndex_Lookup_FindsWhatASegmentHoldsSeveralOf verifies the last
// way of finding a row answers with that route's own operation: a splat holding
// one segment and several, through the spelling of an optional group either
// way, and a placeholder apilive declares to take a slash, which an undeclared
// one on another route does not.
func TestOperationIndex_Lookup_FindsWhatASegmentHoldsSeveralOf(t *testing.T) {
	index, _ := fixtureRecord(map[string]response{
		"GET /api/v4/projects/{id}/jobs/{job_id}/artifacts/*artifact_path":                               {Response: []string{"artifact"}},
		"GET /api/v4/projects/{id}/jobs/artifacts/{ref_name}/download":                                   {Response: []string{"download"}},
		"GET /api/v4/projects/{id}/other/{ref_name}/download":                                            {Response: []string{"other"}},
		"GET /api/v4/projects/{id}/packages/generic/{package_name}/*package_version/(*path/){file_name}": {Response: []string{"package"}},
	})
	cases := []struct {
		name, path, want string
	}{
		{name: "a_splat_of_one", path: "/projects/:project_id/jobs/:job_id/artifacts/a.txt", want: "artifact"},
		{name: "a_splat_of_several", path: "/projects/:project_id/jobs/:job_id/artifacts/build/output/report.txt", want: "artifact"},
		{name: "optional_left_out", path: "/projects/:project_id/packages/generic/pkg/1.0.0/tool.bin", want: "package"},
		{name: "optional_taken", path: "/projects/:project_id/packages/generic/pkg/1.0.0/dist/linux/tool.bin", want: "package"},
		{name: "a_declared_placeholder", path: "/projects/:project_id/jobs/artifacts/feature/my-branch/download", want: "download"},
		{name: "an_undeclared_placeholder", path: "/projects/:project_id/other/feature/my-branch/download"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			found, quality, literal := index.lookup("GET", testCase.path)
			if testCase.want == "" {
				if quality != matchNone {
					t.Errorf("lookup(%q) = %+v, %d; want nothing found", testCase.path, found, quality)
				}
				return
			}
			if quality != matchAcross || literal != "" || !slices.Equal(found.Response, []string{testCase.want}) {
				t.Errorf("lookup(%q) = response %v, quality %d, literal %q; want %q through matchAcross", testCase.path, found.Response, quality, literal, testCase.want)
			}
		})
	}
}

// TestNestedEntityOf_NamesTheEntityOfEveryPropertyNestedNamesLists verifies the
// two maps name one set of properties and keys: every key of a field rendered
// with an entity that sends keys is named with that entity, and a field
// rendered with no entity, with one sending no key, or with one the record
// does not hold, is named in neither, since a key under it is read on nothing.
func TestNestedEntityOf_NamesTheEntityOfEveryPropertyNestedNamesLists(t *testing.T) {
	doc := apilive.Document{Entities: map[string]apilive.Entity{
		"API::Entities::Widget": {Fields: []apilive.Field{
			{Name: "part", Using: "API::Entities::Part"},
			{Name: "hollow", Using: "API::Entities::Hollow"},
			{Name: "missing", Using: "API::Entities::Missing"},
			{Name: "id"},
		}},
		"API::Entities::Part":   {Fields: []apilive.Field{{Name: "archived"}, {Name: "id"}}},
		"API::Entities::Hollow": {},
	}}

	got := nestedEntityOf(doc, "API::Entities::Widget")

	want := map[string]map[string]string{"part": {"archived": "API::Entities::Part", "id": "API::Entities::Part"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nestedEntityOf() = %v, want %v", got, want)
	}
	if names := doc.NestedNames("API::Entities::Widget"); len(names) != len(got) || !slices.Equal(names["part"], slices.Sorted(maps.Keys(got["part"]))) {
		t.Errorf("NestedNames() = %v, want the same properties and keys nestedEntityOf names", names)
	}
	if absent := nestedEntityOf(doc, "API::Entities::Absent"); absent != nil {
		t.Errorf("nestedEntityOf(absent) = %v, want nil", absent)
	}
}

// TestSortFindings_OrderedByPackageThenTypeThenPropertyThenField verifies the
// order a reader meets the findings of either grain in.
//
// The list is read as work: everything about one package arrives together,
// everything about one type of it arrives together inside that, the property a
// nested type sits under groups its findings next, and the field decides the
// rest. Each key is what makes the next one's order meaningful, so the fixture
// names them to disagree with one another on purpose; a list sorted by any one
// of the four alone would otherwise read as correct. The property matters
// because one nested type sits under several, and without it two findings on
// one field tie and come out in whatever order the sort leaves them.
func TestSortFindings_OrderedByPackageThenTypeThenPropertyThenField(t *testing.T) {
	found := []UnpublishedField{
		{Package: "b", Type: "A", Field: "a"},
		{Package: "a", Type: "Z", Field: "z"},
		{Package: "a", Type: "Z", Under: "y", Field: "a"},
		{Package: "a", Type: "Z", Under: "x", Field: "z"},
		{Package: "a", Type: "Z", Field: "a"},
		{Package: "a", Type: "A", Field: "z"},
	}

	sortFindings(found)

	got := make([]string, 0, len(found))
	for _, finding := range found {
		got = append(got, finding.Package+"."+finding.Type+"."+finding.Under+"."+finding.Field)
	}
	want := []string{"a.A..z", "a.Z..a", "a.Z..z", "a.Z.x.z", "a.Z.y.a", "b.A..a"}
	if !slices.Equal(got, want) {
		t.Errorf("sortFindings() = %v, want %v", got, want)
	}
}

// TestSortFindings_OneNestedFieldUnderTwoTypes_IsOrderedByWhatEachWasJudgedAgainst
// verifies the order is total. One nested type under one property of two
// types of a package is reported once for each, with the package, the type,
// the property and the field all equal: commits publishes the author of a
// commit status and of a commit comment as one user type. The sort keeps no
// input order, so two runs over one tree would put the pair either way round;
// the client-go struct each was judged against decides, and the endpoints
// after it. Each case hands the pair over in the wrong order.
func TestSortFindings_OneNestedFieldUnderTwoTypes_IsOrderedByWhatEachWasJudgedAgainst(t *testing.T) {
	statuses := []string{"GET /projects/:/repository/commits/:/statuses"}
	comments := []string{"GET /projects/:/repository/commits/:/comments"}
	author := func(sdkType string, operations []string) UnpublishedField {
		return UnpublishedField{
			Grain: grainType, Package: "internal/tools/commits", Type: "toolutil.BasicUserOutput", Under: "author", Field: "locked",
			SDKType: sdkType, Endpoints: len(operations), Operations: operations,
		}
	}
	cases := []struct {
		name          string
		first, second UnpublishedField
	}{
		{name: "the struct first", first: author("CommitComment", statuses), second: author("CommitStatus", comments)},
		{name: "then the endpoints", first: author("CommitStatus", comments), second: author("CommitStatus", statuses)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			found := []UnpublishedField{tc.second, tc.first}

			sortFindings(found)

			got := make([]string, 0, len(found))
			for _, finding := range found {
				got = append(got, finding.SDKType+" "+strings.Join(finding.Operations, ","))
			}
			want := []string{tc.first.SDKType + " " + strings.Join(tc.first.Operations, ","), tc.second.SDKType + " " + strings.Join(tc.second.Operations, ",")}
			if !slices.Equal(got, want) {
				t.Errorf("sortFindings() = %v, want %v", got, want)
			}
		})
	}
}

// The two entities the index fixture below mounts, one narrower than the
// other, so a merge that took the wrong route's answer is visible.
const (
	firstEntity  = "API::Entities::First"
	secondEntity = "API::Entities::Second"
)

// mergedRouteIndex is a record where two routes are mounted at one path in
// each order, and two more share a shape because they differ only in what they
// call a placeholder. Each pair is one offset route and one keyset route, so
// the merge has something to merge whichever of them the index met first.
func mergedRouteIndex() *operationIndex {
	offsetParams := map[string]apilive.Param{"page": {}, "per_page": {}}
	keysetParams := map[string]apilive.Param{"per_page": {}, "cursor": {}}
	sites := []apilive.KeysetSite{fixtureKeysetSite("cursor")}
	return newOperationIndex(apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Entities: map[string]apilive.Entity{
			firstEntity:  {Fields: []apilive.Field{{Name: "id"}}},
			secondEntity: {Fields: []apilive.Field{{Name: "id"}, {Name: "name"}, {Name: "path"}}},
		},
		Routes: []apilive.Route{
			{Method: "GET", Path: apilive.EndpointPrefix + "/things", Entity: firstEntity, Params: keysetParams, Keyset: sites},
			{Method: "GET", Path: apilive.EndpointPrefix + "/things", Entity: secondEntity, Params: offsetParams},
			{Method: "GET", Path: apilive.EndpointPrefix + "/others", Entity: firstEntity, Params: offsetParams},
			{Method: "GET", Path: apilive.EndpointPrefix + "/others", Entity: secondEntity, Params: keysetParams, Keyset: sites},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/widgets", Entity: firstEntity, Params: keysetParams, Keyset: sites},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:name/widgets", Entity: secondEntity, Params: offsetParams},
		},
	})
}

// fixtureKeysetSite is one place a route's code reaches a keyset paginator,
// asked by the cursors given, in the shape 19.5.0 records the commonest one.
func fixtureKeysetSite(cursors ...string) apilive.KeysetSite {
	return apilive.KeysetSite{
		Paginator: apilive.PaginatorStrategies, File: "lib/api/fixture.rb", Line: 10,
		Text: "present paginate_with_strategies(records)", Cursor: cursors,
	}
}

// TestNewOperationIndex_TwoRoutesMountedAtOnePath_KeepTheFirstAnswerAndMergeThePagination
// verifies what the index does with the handful of paths the record mounts
// twice.
//
// The response it answers with is the first route's, because that is what it
// has always answered with and a reader of a finding needs it not to depend on
// mount order. Pagination is merged instead, in both directions: "some route
// here paginates" is the claim a pagination finding rests on, and dropping the
// second route's params would make it depend on the order the router happened
// to hold them in. The count of routes folded in is what says the answer is a
// union at all.
func TestNewOperationIndex_TwoRoutesMountedAtOnePath_KeepTheFirstAnswerAndMergeThePagination(t *testing.T) {
	index := mergedRouteIndex()

	found, quality, _ := index.lookup("GET", "/things")

	if quality != matchExact {
		t.Fatalf("lookup quality = %v, want an exact match", quality)
	}
	if !slices.Equal(found.Response, []string{"id"}) {
		t.Errorf("response = %v, want the first route's alone", found.Response)
	}
	if !found.Offset || !found.Keyset {
		t.Errorf("operation = offset %t, keyset %t; want both routes' pagination merged in", found.Offset, found.Keyset)
	}
	if found.Routes != 2 {
		t.Errorf("routes = %d, want the two mounted routes counted", found.Routes)
	}
	// The same pair mounted the other way round, which is the half that says
	// the merge is not reading one fixed position.
	reversed, _, _ := index.lookup("GET", "/others")
	if !reversed.Offset || !reversed.Keyset {
		t.Errorf("operation = offset %t, keyset %t; want the merge to be independent of mount order", reversed.Offset, reversed.Keyset)
	}
}

// TestNewOperationIndex_TwoRoutesMerged_UnionTheirParamsAndKeepEveryRequirement
// verifies the merge of the half of a route that is about the request rather
// than the answer.
//
// The params are unioned in both merges, at one path and at one shape, because
// either route may be the one a recorded request reached. Requiredness is the
// one field where the union is not symmetric: a param either route demands is
// required on the merged answer, since the claim an always-sent finding rests
// on is that GitLab lets a caller leave the param out, and a route that demands
// it refutes that claim outright.
func TestNewOperationIndex_TwoRoutesMerged_UnionTheirParamsAndKeepEveryRequirement(t *testing.T) {
	index := newOperationIndex(apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Routes: []apilive.Route{
			{Method: "POST", Path: apilive.EndpointPrefix + "/things", Params: map[string]apilive.Param{"name": {Type: "String"}}},
			{Method: "POST", Path: apilive.EndpointPrefix + "/things", Params: map[string]apilive.Param{"name": {Required: true, Type: "String"}, "path": {}}},
			{Method: "POST", Path: apilive.EndpointPrefix + "/projects/:id/widgets", Params: map[string]apilive.Param{"color": {Required: true}}},
			{Method: "POST", Path: apilive.EndpointPrefix + "/projects/:name/widgets", Params: map[string]apilive.Param{"size": {}}},
		},
	})

	atOnePath, _, _ := index.lookup("POST", "/things")
	if !atOnePath.Params["name"].Required {
		t.Errorf("name = %+v, want the second route's requirement kept", atOnePath.Params["name"])
	}
	if _, declared := atOnePath.Params["path"]; !declared {
		t.Errorf("params = %v, want the second route's own param too", atOnePath.Params)
	}

	atOneShape, _, _ := index.lookup("POST", "/projects/:project_id/widgets")
	if !atOneShape.Params["color"].Required || len(atOneShape.Params) != 2 {
		t.Errorf("params = %v, want both routes' params with the requirement kept", atOneShape.Params)
	}
}

// TestUnionParams_TheRecordsOwnMap_IsNeverWrittenInto verifies the property
// that keeps the merge safe to run over a shared record: the maps being merged
// belong to the routes the record holds, and every reader of those routes sees
// them.
func TestUnionParams_TheRecordsOwnMap_IsNeverWrittenInto(t *testing.T) {
	first := map[string]apilive.Param{"name": {}}
	second := map[string]apilive.Param{"name": {Required: true}, "path": {}}

	merged := unionParams(first, second)

	if len(first) != 1 || first["name"].Required {
		t.Errorf("the first map became %v, want it untouched", first)
	}
	if len(merged) != 2 || !merged["name"].Required {
		t.Errorf("merged = %v, want both params with the requirement kept", merged)
	}
	if got := unionParams(nil, second); len(got) != 2 {
		t.Errorf("unionParams(nil, …) = %v, want the second map", got)
	}
	if got := unionParams(first, nil); len(got) != 1 {
		t.Errorf("unionParams(…, nil) = %v, want the first map", got)
	}
}

// TestNewOperationIndex_TwoRoutesSharingAShape_UnionTheirKeysAndKeepTheFirstEntity
// verifies the other way two routes meet: not at one path, but at one shape,
// because they differ only in what they call a placeholder.
//
// Here the keys are unioned rather than taken from the first, since either
// route may be the one a recorded request really reached. What stays the first
// route's is the entity: the operation is named for it, and the entity behind
// each key is the first route that rendered that key, because a later route
// naming another does not unname it.
func TestNewOperationIndex_TwoRoutesSharingAShape_UnionTheirKeysAndKeepTheFirstEntity(t *testing.T) {
	index := mergedRouteIndex()

	// Spelled with a placeholder of ours, so the exact lookup misses and the
	// shape is what answers.
	found, quality, _ := index.lookup("GET", "/projects/:project_id/widgets")

	if quality != matchExact {
		t.Fatalf("lookup quality = %v, want the shape to answer exactly", quality)
	}
	if !slices.Equal(found.Response, []string{"id", "name", "path"}) {
		t.Errorf("response = %v, want both routes' keys", found.Response)
	}
	if !found.Offset || !found.Keyset {
		t.Errorf("operation = offset %t, keyset %t; want both routes' pagination merged in", found.Offset, found.Keyset)
	}
	if found.Routes != 2 {
		t.Errorf("routes = %d, want the two routes of the shape counted", found.Routes)
	}
	if found.Entity != firstEntity {
		t.Errorf("entity = %q, want the first route's %q", found.Entity, firstEntity)
	}
	if found.EntityOf["id"] != firstEntity || found.EntityOf["name"] != secondEntity {
		t.Errorf("entityOf = %v, want each key kept by the first route that rendered it", found.EntityOf)
	}
}

// TestNewOperationIndex_AnOptionalGroup_IsIndexedUnderEachSpelling verifies
// that a route Grape mounts with an optional group is found by the path a
// caller writes either way. GitLab mounts the scoped search as
// /projects/:id/(-/)search and client-go sends /projects/:id/-/search, so an
// index holding only the parenthesized path matched neither spelling and the
// route read as one GitLab does not serve.
func TestNewOperationIndex_AnOptionalGroup_IsIndexedUnderEachSpelling(t *testing.T) {
	index := newOperationIndex(searchRecord())

	for _, path := range []string{"/projects/:id/-/search", "/projects/:id/search", "/projects/:/-/search"} {
		t.Run(path, func(t *testing.T) {
			found, quality, _ := index.lookup("GET", path)
			if _, declared := found.Params["scope"]; quality != matchExact || !declared {
				t.Errorf("lookup(GET %s) = %v %+v, want the search route exactly", path, quality, found)
			}
		})
	}
}

// TestEntityOf_ARouteMissingEitherHalf_AttributesNothing verifies that an
// attribution is made only where the route names both an entity and the keys
// it sends. A route naming no entity would attribute every key to the empty
// name, which the merge would then keep as a first answer; and one naming an
// entity with no keys has nothing to attribute, which is nil rather than an
// empty map a reader would take for a route that answered.
func TestEntityOf_ARouteMissingEitherHalf_AttributesNothing(t *testing.T) {
	tests := []struct {
		name     string
		entity   string
		response []string
	}{
		{name: "no entity", response: []string{"id"}},
		{name: "no keys", entity: firstEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := entityOf(tt.entity, tt.response); got != nil {
				t.Errorf("entityOf(%q, %v) = %v, want nil", tt.entity, tt.response, got)
			}
		})
	}
	if got := entityOf(firstEntity, []string{"id"}); got["id"] != firstEntity || len(got) != 1 {
		t.Errorf("entityOf(%q, [id]) = %v, want id attributed to it", firstEntity, got)
	}
}

// TestOperationIndexLookup_AnEmptyIdentifier_IsNotTemplatedIntoAPlaceholder
// verifies the one segment the loose lookup refuses to stand in for.
//
// A placeholder stands for a value the caller supplied, and no value at all is
// not one. Accepting an empty segment is how /projects//statistics matched the
// documented /projects/:id/statistics, which counted the requests this server
// makes with an empty identifier as endpoints GitLab serves: precisely the
// class of broken request this dimension exists to notice.
func TestOperationIndexLookup_AnEmptyIdentifier_IsNotTemplatedIntoAPlaceholder(t *testing.T) {
	index, _ := fixtureRecord(map[string]response{
		"GET /api/v4/projects/{id}/statistics": {Response: []string{"commit_count"}},
	})

	_, quality, literal := index.lookup("GET", "/projects//statistics")

	if quality != matchNone {
		t.Errorf("lookup matched %v on the literal %q, want no match at all for an empty identifier", quality, literal)
	}
}

// TestShapeCheck_ARecordKeyThatNamesNoMethod_IsSkipped verifies that a key the
// index cannot split is passed over rather than indexed under a method of "".
// Every key the generator writes is "METHOD /path", so this is a guard against
// a hand-edited or future-schema record, and skipping is the honest response:
// an entry nothing can address contributes no response names, and inventing a
// method for it would answer a lookup with somebody else's fields.
func TestShapeCheck_ARecordKeyThatNamesNoMethod_IsSkipped(t *testing.T) {
	root := recordIn(t, map[string]response{
		"malformed-key-with-no-method": {Response: []string{"never_seen"}},
		"GET /api/v4/version":          {Response: []string{"version"}},
	})
	rows := []requestinventory.Row{{Package: "p", Kind: "rest", Method: "GET", Path: "/version"}}
	published := []publishedType{{Package: "p", Name: "Output", Fields: []string{"never_seen", "version"}}}

	check := shapeCheck(root, rows, published)

	if len(check.Unpublished) != 1 || check.Unpublished[0].Field != "never_seen" {
		t.Errorf("unpublished = %+v, want the field only the unaddressable entry declares", check.Unpublished)
	}
}

// TestOperationIndex_ValuedLiteral_MatchesOnlyALiteralTheRecordDeclares
// verifies the one loose match the type grain accepts (issue 2021). client-go
// spells GetGroupDatadogIntegration's slug as the literal datadog, where GitLab
// mounts one route for every integration under :slug and lists datadog among
// the values the slug takes, so the record says itself that the literal
// reaches that route. A literal the placeholder does not list, and a
// placeholder that lists no values, are still loose, since either would be a
// guess.
func TestOperationIndex_ValuedLiteral_MatchesOnlyALiteralTheRecordDeclares(t *testing.T) {
	const integration = "API::Entities::Integration"
	index := newOperationIndex(apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Entities:      map[string]apilive.Entity{integration: {Fields: []apilive.Field{{Name: "id"}, {Name: "properties"}}}},
		Routes: []apilive.Route{
			{
				Method: "GET", Path: apilive.EndpointPrefix + "/groups/:id/integrations/:slug", Entity: integration,
				Params: map[string]apilive.Param{"slug": {Type: "String", Values: []string{"datadog", "jira"}}},
			},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/widgets/:name", Entity: integration},
			{
				Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/(-/)gadgets/:kind", Entity: integration,
				Params: map[string]apilive.Param{"kind": {Type: "String", Values: []string{"blue"}}},
			},
			{
				Method: "GET", Path: apilive.EndpointPrefix + "/state/:id/events/:event", Entity: integration,
				Params: map[string]apilive.Param{"state": {Type: "String", Values: []string{"state"}}},
			},
		},
	})
	cases := []struct {
		name, path string
		want       bool
	}{
		{name: "a literal the placeholder lists", path: "/groups/:/integrations/datadog", want: true},
		{name: "a literal the placeholder lists, under an optional group", path: "/projects/:/-/gadgets/blue", want: true},
		{name: "a literal the placeholder does not list", path: "/groups/:/integrations/slack"},
		{name: "a placeholder that lists no values", path: "/projects/:/widgets/blue"},
		{name: "a literal only a query param named as a segment of the route lists", path: "/state/:/events/state"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, quality, literal := index.lookup("GET", testCase.path)
			if quality != matchLoose || literal == "" {
				t.Fatalf("lookup(%q) = %v with literal %q, want a loose match", testCase.path, quality, literal)
			}

			found, ok := index.valuedLiteral("GET", testCase.path, literal)

			if ok != testCase.want {
				t.Fatalf("valuedLiteral(%q, %q) = %t, want %t", testCase.path, literal, ok, testCase.want)
			}
			if ok && found.Entity != integration {
				t.Errorf("valuedLiteral answered with %q, want the route's own entity %q", found.Entity, integration)
			}
		})
	}
	if _, ok := index.valuedLiteral("GET", "/groups/:/integrations/datadog", ""); ok {
		t.Error("valuedLiteral matched with no literal, which a loose match always names")
	}
	if _, ok := index.valuedLiteral("POST", "/groups/:/integrations/datadog", "datadog"); ok {
		t.Error("valuedLiteral matched a method the record mounts no route for")
	}
}
