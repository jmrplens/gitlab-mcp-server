// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// nestedWindow is an object with two required members, the shape of a relative
// date filter.
type nestedWindow struct {
	Unit   string `json:"unit"   jsonschema:"Unit,required"`
	Amount int    `json:"amount" jsonschema:"How many,required"`
	Note   string `json:"note,omitempty"`
}

// nestedRow is one entry of a list, with a required text, a required list of
// its own objects left out more often than not, and a required set of values.
type nestedRow struct {
	Key     string         `json:"key"               jsonschema:"Name,required"`
	Windows []nestedWindow `json:"windows,omitempty"`
}

// nestedFilters holds an object below an object.
type nestedFilters struct {
	ClosedAfter *nestedWindow `json:"closed_after,omitempty"`
}

// nestedInput is an action's input whose objects have required members.
type nestedInput struct {
	ProjectID string            `json:"project_id"        jsonschema:"Project,required"`
	Filters   *nestedFilters    `json:"filters,omitempty"`
	Rows      []nestedRow       `json:"rows,omitempty"`
	Span      nestedWindow      `json:"span,omitzero"`
	Labels    map[string]string `json:"labels,omitempty"`
	Count     *int              `json:"count,omitempty"`
}

// nestedRoute is a route over nestedInput that counts its runs.
func nestedRoute(ran *int) ActionRoute {
	return RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ nestedInput) (testOutput, error) {
		*ran++
		return testOutput{Result: "ran"}, nil
	})
}

// refusalText returns the text of a refusal, or "" for none.
func refusalText(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	return result.Content[0].(*mcp.TextContent).Text
}

// TestMissingNestedParamsRefusal_NamesEachMissingMemberByItsPath verifies the
// check of the required members below the root: each is named by its whole
// path, in the object of an object and in the entries of a list, an object
// sent for a list included, and everything that is not such a member is let
// through: an object or a list left out or null, a zero, a key in another
// case, a free-form map, and a value that is no object, which the handler's
// decoder refuses in its own words.
func TestMissingNestedParamsRefusal_NamesEachMissingMemberByItsPath(t *testing.T) {
	ran := 0
	route := nestedRoute(&ran)
	window := func(members map[string]any) map[string]any {
		return map[string]any{"filters": map[string]any{"closed_after": members}}
	}
	tooMany := make([]any, 20)
	for i := range tooMany {
		tooMany[i] = map[string]any{}
	}
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"a number left out", window(map[string]any{"unit": "DAY"}), "missing required params: filters.closed_after.amount. Nothing was sent."},
		{"a null number", window(map[string]any{"unit": "DAY", "amount": nil}), "missing required params: filters.closed_after.amount. Nothing was sent."},
		{"an empty object", window(map[string]any{}), "missing required params: filters.closed_after.amount, filters.closed_after.unit. Nothing was sent."},
		{"a misspelled member", window(map[string]any{"unit": "DAY", "amounts": 3}), "missing required params: filters.closed_after.amount. Unknown params beside them: filters.closed_after.amounts. Nothing was sent."},
		{"the second entry of a list", map[string]any{"rows": []any{map[string]any{"key": "a"}, map[string]any{}}}, "missing required params: rows[1].key. Nothing was sent."},
		{"a null entry of a list", map[string]any{"rows": []any{nil}}, "missing required params: rows[0].key. Nothing was sent."},
		{"an object sent for a list", map[string]any{"rows": map[string]any{}}, "missing required params: rows[0].key. Nothing was sent."},
		{"a list below a list", map[string]any{"rows": []any{map[string]any{"key": "a", "windows": []any{map[string]any{"unit": "DAY"}}}}}, "missing required params: rows[0].windows[0].amount. Nothing was sent."},
		{"the lists of two entries", map[string]any{"rows": []any{
			map[string]any{"key": "a", "windows": []any{map[string]any{"unit": "DAY"}}},
			map[string]any{"key": "b", "windows": []any{map[string]any{"amount": 1}}},
		}}, "missing required params: rows[0].windows[0].amount, rows[1].windows[0].unit. Nothing was sent."},
		{"an entry of a list beside a text", map[string]any{"rows": []any{"a", map[string]any{}}}, "missing required params: rows[1].key. Nothing was sent."},
		{"more than a refusal names", map[string]any{"rows": tooMany}, "rows[9].key and more. Nothing was sent."},
		{"the zeros of both", window(map[string]any{"unit": "", "amount": 0}), ""},
		{"a null text, which the decoder reads as an empty one", map[string]any{"rows": []any{map[string]any{"key": nil}}}, ""},
		{"another case of the key", window(map[string]any{"Unit": "DAY", "AMOUNT": 3}), ""},
		{"a key the decoder folds outside ASCII", map[string]any{"rows": []any{map[string]any{"\u212Aey": "a"}}}, ""},
		{"a null beside another case of the key that gives it", window(map[string]any{"unit": "DAY", "amount": nil, "Amount": 3}), ""},
		{"a null object", map[string]any{"filters": nil, "rows": nil}, ""},
		{"a null object below one", map[string]any{"filters": map[string]any{"closed_after": nil}}, ""},
		{"an empty list", map[string]any{"rows": []any{}}, ""},
		{"a free-form map", map[string]any{"labels": map[string]any{"unit": "x"}}, ""},
		{"a text for an object", map[string]any{"filters": `{"closed_after":{}}`}, ""},
		{"a text for a list", map[string]any{"rows": `[{}]`}, ""},
		{"a text for the entry of a list", map[string]any{"rows": []any{"a"}}, ""},
		{"a number that does not decode", map[string]any{"count": "1e400", "rows": []any{map[string]any{}}}, ""},
		{"a required param of the root, which the dispatchers check", map[string]any{}, ""},
		{"no params", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := refusalText(MissingNestedParamsRefusal("demo/run", route, tc.params))
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("refusal = %q, want it to contain %q", got, tc.want)
			}
			if tc.want != "" && !strings.HasPrefix(got, "demo/run: ") {
				t.Errorf("refusal = %q, want the call named first", got)
			}
		})
	}
	t.Run("a route with no input type is judged as the params were sent", func(t *testing.T) {
		untyped := ActionRoute{InputSchema: route.InputSchema}
		if got := refusalText(MissingNestedParamsRefusal("demo", untyped, window(map[string]any{"unit": "DAY"}))); !strings.Contains(got, "filters.closed_after.amount") {
			t.Errorf("refusal = %q, want the member named", got)
		}
	})
	t.Run("a null for one of a set of values is that member left out", func(t *testing.T) {
		closed := ActionRoute{InputSchema: map[string]any{"properties": map[string]any{"rule": map[string]any{
			"required":   []any{"kind", "name"},
			"properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []any{"regex"}}, "name": map[string]any{"type": "string"}},
		}}}}
		got := refusalText(MissingNestedParamsRefusal("demo", closed, map[string]any{"rule": map[string]any{"kind": nil, "name": nil}}))
		if want := "demo: missing required params: rule.kind. Nothing was sent."; got != want {
			t.Errorf("refusal = %q, want %q", got, want)
		}
	})
	t.Run("a route with no schema refuses nothing", func(t *testing.T) {
		if got := MissingNestedParamsRefusal("demo", ActionRoute{}, window(map[string]any{})); got != nil {
			t.Errorf("refusal = %q, want none", refusalText(got))
		}
	})
}

// TestMissingNestedParamsRefusal_KeysThatDifferInCase_AreJudgedAsOneValue
// verifies that the check asks for a member when, and only when, the handler's
// decoder is left without it: the keys of an object that fill one field are
// filled one over the other in the order of their names, so two objects are
// one with the members of both, and of two lists the last one says how many
// entries there are, each filled over the entry at its place before. A null
// takes away what a list or a pointer was given before it, an empty list the
// entries before it, and a null for any other field changes nothing. What the
// decoder makes of each case is asserted beside what the check says of it.
func TestMissingNestedParamsRefusal_KeysThatDifferInCase_AreJudgedAsOneValue(t *testing.T) {
	ran := 0
	route := nestedRoute(&ran)
	day := map[string]any{"unit": "DAY", "amount": 3}
	complete := &nestedFilters{ClosedAfter: &nestedWindow{Unit: "DAY", Amount: 3}}
	cases := []struct {
		name    string
		params  map[string]any
		decoded nestedInput
		want    string
	}{
		{
			"the last object has the members",
			map[string]any{"filters": map[string]any{"Closed_After": map[string]any{}, "closed_after": day}},
			nestedInput{Filters: complete},
			"",
		},
		{
			"the first object has the members",
			map[string]any{"filters": map[string]any{"Closed_After": day, "closed_after": map[string]any{}}},
			nestedInput{Filters: complete},
			"",
		},
		{
			"each object has one of them",
			map[string]any{"Filters": map[string]any{"closed_after": map[string]any{"unit": "DAY"}}, "filters": map[string]any{"closed_after": map[string]any{"amount": 3}}},
			nestedInput{Filters: complete},
			"",
		},
		{
			"neither object has one",
			map[string]any{"Filters": map[string]any{"closed_after": map[string]any{"unit": "DAY", "x": 1}}, "filters": map[string]any{"closed_after": map[string]any{"x": 1}}},
			nestedInput{Filters: &nestedFilters{ClosedAfter: &nestedWindow{Unit: "DAY"}}},
			"missing required params: filters.closed_after.amount. Unknown params beside them: filters.closed_after.x. Nothing was sent.",
		},
		{
			"the last list is empty",
			map[string]any{"Rows": []any{map[string]any{}}, "rows": []any{}},
			nestedInput{Rows: []nestedRow{}},
			"",
		},
		{
			"the last list has more entries",
			map[string]any{"Rows": []any{map[string]any{"key": "a"}}, "rows": []any{map[string]any{}, map[string]any{}}},
			nestedInput{Rows: []nestedRow{{Key: "a"}, {}}},
			"missing required params: rows[1].key. Nothing was sent.",
		},
		{
			"the last list has fewer entries",
			map[string]any{"ROWS": []any{map[string]any{"key": "a"}, map[string]any{}}, "rows": []any{nil}},
			nestedInput{Rows: []nestedRow{{Key: "a"}}},
			"",
		},
		{
			"an entry of the first list lies past a shorter one",
			map[string]any{"ROWS": []any{map[string]any{"key": "a"}, map[string]any{"key": "b"}}, "ROws": []any{map[string]any{}}, "rows": []any{map[string]any{}, map[string]any{}, map[string]any{}}},
			nestedInput{Rows: []nestedRow{{Key: "a"}, {Key: "b"}, {}}},
			"missing required params: rows[2].key. Nothing was sent.",
		},
		{
			"an empty list comes between two",
			map[string]any{"ROWS": []any{map[string]any{"key": "a"}}, "ROws": []any{}, "rows": []any{map[string]any{}}},
			nestedInput{Rows: []nestedRow{{}}},
			"missing required params: rows[0].key. Nothing was sent.",
		},
		{
			"a null comes between two lists",
			map[string]any{"ROWS": []any{map[string]any{"key": "a"}}, "ROws": nil, "rows": []any{map[string]any{}}},
			nestedInput{Rows: []nestedRow{{}}},
			"missing required params: rows[0].key. Nothing was sent.",
		},
		{
			"the last list is null",
			map[string]any{"Rows": []any{map[string]any{}}, "rows": nil},
			nestedInput{},
			"",
		},
		{
			"the last object is null",
			map[string]any{"filters": map[string]any{"Closed_After": map[string]any{"unit": "DAY"}, "closed_after": nil}},
			nestedInput{Filters: &nestedFilters{}},
			"",
		},
		{
			"a null comes between two objects",
			map[string]any{"filters": map[string]any{"CLOSED_AFTER": day, "Closed_After": nil, "closed_after": map[string]any{"unit": "DAY"}}},
			nestedInput{Filters: &nestedFilters{ClosedAfter: &nestedWindow{Unit: "DAY"}}},
			"missing required params: filters.closed_after.amount. Nothing was sent.",
		},
		{
			"a null number leaves the one before it",
			map[string]any{"filters": map[string]any{"closed_after": map[string]any{"unit": "DAY", "Amount": 3, "amount": nil}}},
			nestedInput{Filters: complete},
			"",
		},
		{
			"a null leaves an object that is no pointer",
			map[string]any{"Span": map[string]any{"unit": "DAY"}, "span": nil},
			nestedInput{Span: nestedWindow{Unit: "DAY"}},
			"missing required params: span.amount. Nothing was sent.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.params)
			if err != nil {
				t.Fatalf("write the params: %v", err)
			}
			var decoded nestedInput
			if err = json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(decoded, tc.decoded) {
				t.Fatalf("the params decode to %+v, %v, want %+v", decoded, err, tc.decoded)
			}
			got := refusalText(MissingNestedParamsRefusal("demo", route, tc.params))
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// TestMissingNestedParamsRefusal_ANullAfterARequiredList_TakesItAway verifies
// that a required member given under one spelling and null under a later one is
// missing: the decoder empties the list with the null. The same null written
// before the list, or for a member that is no list, leaves what was given.
func TestMissingNestedParamsRefusal_ANullAfterARequiredList_TakesItAway(t *testing.T) {
	type linked struct {
		IDs  []int64 `json:"work_item_ids"       jsonschema:"Items to link,required"`
		Type string  `json:"link_type,omitempty"`
	}
	type input struct {
		Linked *linked `json:"linked_items,omitempty"`
	}
	derived := RouteAction(nil, func(context.Context, *gitlabclient.Client, input) (testOutput, error) {
		return testOutput{}, nil
	}).InputSchema
	// A schema written by hand says array alone, where the derived one has a
	// null beside it.
	written := map[string]any{"type": "object", "properties": map[string]any{
		"linked_items": map[string]any{
			"type": "object", "required": []any{"work_item_ids"},
			"properties": map[string]any{
				"work_item_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
				"link_type":     map[string]any{"type": "string"},
			},
		},
	}}
	const missing = "missing required params: linked_items.work_item_ids. Nothing was sent."
	for _, tc := range []struct {
		name   string
		params map[string]any
		ids    []int64
		want   string
	}{
		{"a null after the list", map[string]any{"Work_item_ids": []any{1}, "work_item_ids": nil}, nil, missing},
		{"a null before the list", map[string]any{"Work_item_ids": nil, "work_item_ids": []any{1}}, []int64{1}, ""},
		{"the list alone", map[string]any{"work_item_ids": []any{1}}, []int64{1}, ""},
	} {
		for kind, inputSchema := range map[string]map[string]any{"derived": derived, "written by hand": written} {
			t.Run(tc.name+", schema "+kind, func(t *testing.T) {
				params := map[string]any{"linked_items": tc.params}
				encoded, marshalErr := json.Marshal(params)
				if marshalErr != nil {
					t.Fatalf("write the params: %v", marshalErr)
				}
				var decoded input
				if decodeErr := json.Unmarshal(encoded, &decoded); decodeErr != nil || decoded.Linked == nil || !slices.Equal(decoded.Linked.IDs, tc.ids) {
					t.Fatalf("the params decode to %+v, %v, want the ids %v", decoded.Linked, decodeErr, tc.ids)
				}
				if got := refusalText(MissingNestedParamsRefusal("demo", ActionRoute{InputSchema: inputSchema}, params)); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
					t.Errorf("refusal = %q, want %q", got, tc.want)
				}
			})
		}
	}
}

// TestMissingNestedParamsRefusal_AMemberGitLabTakesMissing_IsLetThrough
// verifies the exemptions: the member an entry of [nestedRequiredExemptions]
// names for the action is not asked for, its siblings are, and no other action
// is given it.
func TestMissingNestedParamsRefusal_AMemberGitLabTakesMissing_IsLetThrough(t *testing.T) {
	type variable struct {
		Key   string `json:"key"   jsonschema:"Name,required"`
		Value string `json:"value" jsonschema:"Value,required"`
	}
	type input struct {
		Variables []variable `json:"variables,omitempty"`
	}
	route := RouteAction(nil, func(context.Context, *gitlabclient.Client, input) (testOutput, error) {
		return testOutput{}, errors.New("not called")
	})
	for _, tc := range []struct {
		name, action string
		entry        map[string]any
		want         string
	}{
		{"the exempt member", "pipeline.create", map[string]any{"key": "A"}, ""},
		{"its sibling", "pipeline.create", map[string]any{"value": "1"}, "missing required params: variables[0].key."},
		{"another action", "job.play", map[string]any{"key": "A"}, "missing required params: variables[0].value."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route.ActionID = tc.action
			got := refusalText(MissingNestedParamsRefusal("demo", route, map[string]any{"variables": []any{tc.entry}}))
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// TestMissingNestedParamsRefusal_ManyUnknownMembers_NamesTheFirstTen verifies
// what a refusal says of an object full of members the schema does not name:
// the first ten by name and that there are more, whatever order a map gives
// them in, for one object and for the entries of a list together.
func TestMissingNestedParamsRefusal_ManyUnknownMembers_NamesTheFirstTen(t *testing.T) {
	ran := 0
	route := nestedRoute(&ran)
	junk := map[string]any{}
	for i := range 40 {
		junk["junk"+strconv.Itoa(10+i)] = i
	}
	named := func(path string) string {
		names := make([]string, 10)
		for i := range names {
			names[i] = path + ".junk" + strconv.Itoa(10+i)
		}
		return " Unknown params beside them: " + strings.Join(names, ", ") + " and more. Nothing was sent."
	}
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"one object", map[string]any{"filters": map[string]any{"closed_after": junk}}, "filters.closed_after.amount, filters.closed_after.unit." + named("filters.closed_after")},
		{"the entries of a list", map[string]any{"rows": []any{junk, junk}}, "rows[0].key, rows[1].key." + named("rows[0]")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := refusalText(MissingNestedParamsRefusal("demo", route, tc.params))
			if want := "demo: missing required params: " + tc.want; got != want {
				t.Errorf("refusal = %q, want %q", got, want)
			}
		})
	}
}

// TestMissingNestedParamsRefusal_AroundTenNames_SaysThereAreMoreOnlyPastTen
// verifies the bound on what a refusal names: ten names are all of them, an
// eleventh is what "and more" stands for, wherever in the params it is, and an
// object that misses nothing has none of its unknown members named.
func TestMissingNestedParamsRefusal_AroundTenNames_SaysThereAreMoreOnlyPastTen(t *testing.T) {
	ran := 0
	route := nestedRoute(&ran)
	junk := func(count int) map[string]any {
		members := map[string]any{}
		for i := range count {
			members["junk"+strconv.Itoa(10+i)] = i
		}
		return members
	}
	complete := junk(2)
	complete["key"] = "k"
	names := func(format func(i int) string) string {
		list := make([]string, 10)
		for i := range list {
			list[i] = format(i)
		}
		return strings.Join(list, ", ")
	}
	unknown := names(func(i int) string { return "rows[0].junk" + strconv.Itoa(10+i) })
	missing := names(func(i int) string { return "rows[" + strconv.Itoa(i) + "].key" })
	for _, tc := range []struct {
		name string
		rows []any
		want string
	}{
		{"ten missing", slices.Repeat([]any{map[string]any{}}, 10), missing + "."},
		{"eleven missing", slices.Repeat([]any{map[string]any{}}, 11), missing + " and more."},
		{"ten unknown in one entry", []any{junk(10)}, "rows[0].key. Unknown params beside them: " + unknown + "."},
		{"ten unknown in one entry and one in the next", []any{junk(10), junk(1)}, "rows[0].key, rows[1].key. Unknown params beside them: " + unknown + " and more."},
		{"unknown in an entry that misses nothing", []any{complete, map[string]any{}}, "rows[1].key."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := refusalText(MissingNestedParamsRefusal("demo", route, map[string]any{"rows": tc.rows}))
			if want := "demo: missing required params: " + tc.want + " Nothing was sent."; got != want {
				t.Errorf("refusal = %q, want %q", got, want)
			}
		})
	}
}

// TestFirstNames_AFullList_KeepsTheElevenThatSortFirst verifies which names are
// kept for a refusal, whatever the order they come in: the eleventh, which says
// there are more than it names, a name that sorts before one held, and none
// past the eleventh or held already.
func TestFirstNames_AFullList_KeepsTheElevenThatSortFirst(t *testing.T) {
	names := func(numbers ...int) []string {
		list := make([]string, len(numbers))
		for i, number := range numbers {
			list[i] = "junk" + strconv.Itoa(number)
		}
		return list
	}
	ten := names(11, 12, 13, 14, 15, 16, 17, 18, 19, 20)
	eleven := append(slices.Clone(ten), "junk21")
	for _, tc := range []struct {
		name string
		held []string
		add  string
		want []string
	}{
		{"an eleventh that sorts last", ten, "junk21", eleven},
		{"a twelfth that sorts last", eleven, "junk22", eleven},
		{"a twelfth that sorts first", eleven, "junk10", append([]string{"junk10"}, ten...)},
		{"one held already", ten, "junk15", ten},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstNames(slices.Clone(tc.held), tc.add); !slices.Equal(got, tc.want) {
				t.Errorf("firstNames(%q) = %q, want %q", tc.add, got, tc.want)
			}
		})
	}
}

// TestRequiresBelow_OnlyAMemberUnderTheRoot_IsAsked verifies which schemas the
// check of the nested members reads a call for: one that requires a member of
// an object or of a list's entries at any depth, and not one whose only
// required params are the root's.
func TestRequiresBelow_OnlyAMemberUnderTheRoot_IsAsked(t *testing.T) {
	object := func(name string, value any) map[string]any {
		return map[string]any{"type": "object", "properties": map[string]any{name: value}}
	}
	requiring := map[string]any{"type": "object", "properties": map[string]any{"key": map[string]any{"type": "string"}}, "required": []any{"key"}}
	optional := object("key", map[string]any{"type": "string"})
	for _, tc := range []struct {
		name   string
		schema map[string]any
		want   bool
	}{
		{"the root alone requires one", requiring, false},
		{"an object that requires none", object("filter", optional), false},
		{"an object that requires one", object("filter", requiring), true},
		{"the entries of a list", object("rows", map[string]any{"type": "array", "items": requiring}), true},
		{"the entries of a list that require none", object("rows", map[string]any{"type": "array", "items": optional}), false},
		{"an object below an object", object("filter", object("window", requiring)), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := requiresBelow(tc.schema); got != tc.want {
				t.Errorf("requiresBelow() = %t, want %t", got, tc.want)
			}
		})
	}
}

// caseVariants returns the first count spellings of name that differ from it in
// the case of a letter.
func caseVariants(name string, count int) []string {
	variants := make([]string, 0, count)
	for number := 1; number <= count; number++ {
		letters := []byte(name)
		bit := 0
		for at, letter := range letters {
			if letter == '_' {
				continue
			}
			if number&(1<<bit) != 0 {
				letters[at] = letter - 'a' + 'A'
			}
			bit++
		}
		variants = append(variants, string(letters))
	}
	return variants
}

// manyKeysInput is an action's input with a list whose name has letters enough
// for tens of thousands of keys that fill it.
type manyKeysInput struct {
	Rows []nestedRow `json:"rows_of_the_upload,omitempty"`
}

// manyKeysParams returns params that fill the list of [manyKeysInput] from
// many keys, each a list of one entry, and then from its own, a long one of
// numbers, which no refusal cuts short.
func manyKeysParams(keys, entries int) map[string]any {
	params := make(map[string]any, keys+1)
	for _, key := range caseVariants("rows_of_the_upload", keys) {
		params[key] = []any{1}
	}
	params["rows_of_the_upload"] = slices.Repeat([]any{1}, entries)
	return params
}

// TestMissingNestedParamsRefusal_ManyKeysOfOneList_MeetEachEntryOnce verifies
// the cost of the check grows with what a call gives and not with its keys
// times its entries: with this many of both, meeting every list for every
// entry takes minutes, and meeting each entry once a fraction of a second.
func TestMissingNestedParamsRefusal_ManyKeysOfOneList_MeetEachEntryOnce(t *testing.T) {
	route := RouteAction(nil, func(context.Context, *gitlabclient.Client, manyKeysInput) (testOutput, error) {
		return testOutput{}, errors.New("not called")
	})
	params := manyKeysParams(60_000, 2_000_000)
	start := time.Now()
	if got := MissingNestedParamsRefusal("demo", route, params); got != nil {
		t.Errorf("refusal = %q, want none", refusalText(got))
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("the check took %s, want the time of one pass over the params", elapsed)
	}
}

// BenchmarkMissingNestedParamsRefusal_AFullBody measures the check on the most
// a request body of 4 MiB has room for: keys the schema does not name, in an
// object with required members and at the root, and the complete entries of a
// list. Each has to stay near what decoding the same params costs, which the
// handler pays again.
func BenchmarkMissingNestedParamsRefusal_AFullBody(b *testing.B) {
	const many = 350_000
	ran := 0
	route := nestedRoute(&ran)
	junk := make(map[string]any, many)
	rows := make([]any, many)
	for i := range many {
		junk["k"+strconv.Itoa(i)] = 1
		rows[i] = map[string]any{"key": "a"}
	}
	for name, params := range map[string]map[string]any{
		"unknown keys of an object": {"filters": map[string]any{"closed_after": junk}},
		"unknown keys of the root":  junk,
		"the entries of a list":     {"rows": rows},
		"a free-form map":           {"labels": junk},
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				MissingNestedParamsRefusal("demo", route, params)
			}
		})
	}
}

// TestNestedParamsTakenMissing_ListsEachExemptionByActionAndPath verifies the
// list the catalog's test holds to the catalog: sorted, one entry per action
// and member, each entry of the table with a reason.
func TestNestedParamsTakenMissing_ListsEachExemptionByActionAndPath(t *testing.T) {
	names := NestedParamsTakenMissing()
	if !slices.IsSorted(names) || len(slices.Compact(slices.Clone(names))) != len(names) {
		t.Errorf("NestedParamsTakenMissing() = %v, want it sorted with no name twice", names)
	}
	for _, want := range []string{"mr_review.discussion_create position.base_sha", "pipeline.create variables[].value"} {
		t.Run(want, func(t *testing.T) {
			if !slices.Contains(names, want) {
				t.Errorf("NestedParamsTakenMissing() = %v, want %q among them", names, want)
			}
		})
	}
	for _, exemption := range nestedRequiredExemptions {
		t.Run(exemption.path, func(t *testing.T) {
			if exemption.reason == "" || len(exemption.actions) == 0 {
				t.Errorf("exemption = %+v, want a reason and the actions it is for", exemption)
			}
		})
	}
}

// TestMakeMetaHandler_MissingNestedParam_IsRefusedBeforeAnythingElse verifies
// the meta dispatcher refuses a call that leaves out a required member before
// the handler runs, before a destructive action is offered for confirmation
// and before a safe-mode preview, in the words of the check.
func TestMakeMetaHandler_MissingNestedParam_IsRefusedBeforeAnythingElse(t *testing.T) {
	params := map[string]any{"project_id": "1", "filters": map[string]any{"closed_after": map[string]any{"unit": "DAY"}}}
	const want = "demo/run: missing required params: filters.closed_after.amount. Nothing was sent."
	for _, tc := range []struct {
		name string
		with func(ActionRoute) ActionRoute
	}{
		{"an action that runs", func(route ActionRoute) ActionRoute { return route }},
		{"a destructive action", func(route ActionRoute) ActionRoute {
			route.Destructive = true
			return route
		}},
		{"an action answered with a preview", func(route ActionRoute) ActionRoute {
			return route.WrapHandler(func(ActionFunc) ActionFunc {
				return func(context.Context, map[string]any) (any, error) {
					return testOutput{Result: "preview"}, nil
				}
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := 0
			handler := MakeMetaHandler("demo", ActionMap{"run": tc.with(nestedRoute(&ran))}, nil)
			result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "run", Params: params})
			if err != nil || !result.IsError || ran != 0 {
				t.Fatalf("handler = %+v, %v (ran %d), want a refusal and no run", result, err, ran)
			}
			if got := refusalText(result); got != want {
				t.Errorf("handler text = %q, want %q", got, want)
			}
		})
	}
	t.Run("the whole object runs", func(t *testing.T) {
		ran := 0
		handler := MakeMetaHandler("demo", ActionMap{"run": nestedRoute(&ran)}, nil)
		whole := map[string]any{"project_id": "1", "filters": map[string]any{"closed_after": map[string]any{"unit": "DAY", "amount": 0}}}
		result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "run", Params: whole})
		if err != nil || result.IsError || ran != 1 {
			t.Errorf("handler = %+v, %v (ran %d), want it run", result, err, ran)
		}
	})
}
