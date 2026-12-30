// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"
	"testing"
)

// TestServableEnum_TakesOnlyNonEmptyStrings verifies what an enum may be
// served as: a list of non-empty strings, in any slice type the catalog
// writes, and nothing else. An integer, a null, an empty string or a value
// that is no list is what Gemini's function parameters refuse (issue 1508).
func TestServableEnum_TakesOnlyNonEmptyStrings(t *testing.T) {
	for _, tc := range []struct {
		name string
		enum any
		want bool
	}{
		{"strings as []any", []any{"asc", "desc"}, true},
		{"strings as []string", []string{"private", "public"}, true},
		{"empty list", []any{}, true},
		{"integers", []any{0, 30, 40}, false},
		{"integers as []int", []int{10, 20}, false},
		{"a string beside an empty one", []any{"onTrack", ""}, false},
		{"a string beside null", []any{"x", nil}, false},
		{"booleans", []any{true, false}, false},
		{"no list", "asc", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ServableEnum(tc.enum); got != tc.want {
				t.Errorf("ServableEnum(%#v) = %t, want %t", tc.enum, got, tc.want)
			}
		})
	}
}

// TestUnservableEnums_FindsEveryNestingTheWalkReads verifies the paths the
// check reports, sorted: a property, an item, a property of an item, a
// definition and a branch of a combinator, each by the keywords that reach
// it, and never a property merely named enum or items, which is a name and no
// keyword.
func TestUnservableEnums_FindsEveryNestingTheWalkReads(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"level":  map[string]any{"type": "integer", "enum": []any{10, 20}},
			"sort":   map[string]any{"type": "string", "enum": []any{"asc", "desc"}},
			"levels": map[string]any{"type": "array", "items": map[string]any{"enum": []any{30, 40}}},
			"rules": map[string]any{"type": "array", "items": map[string]any{
				"properties": map[string]any{"kind": map[string]any{"enum": []any{0, 1, nil}}},
			}},
			"enum":  map[string]any{"type": "string"},
			"items": map[string]any{"type": "string", "enum": []any{"a"}},
		},
		"$defs":    map[string]any{"status": map[string]any{"enum": []any{"onTrack", ""}}},
		"anyOf":    []any{map[string]any{"properties": map[string]any{"x": map[string]any{"enum": []any{true}}}}},
		"else":     map[string]any{"enum": []any{"fine"}},
		"oneOf":    "not a list",
		"title":    "ignored",
		"required": []any{"level"},
	}
	want := []string{
		"$defs/status",
		"anyOf/0/properties/x",
		"properties/level",
		"properties/levels/items",
		"properties/rules/items/properties/kind",
	}
	if got := UnservableEnums(schema); !reflect.DeepEqual(got, want) {
		t.Errorf("UnservableEnums() = %v, want %v", got, want)
	}
	if got := UnservableEnums(map[string]any{"properties": map[string]any{"sort": map[string]any{"enum": []string{"asc"}}}}); got != nil {
		t.Errorf("UnservableEnums(servable only) = %v, want nil", got)
	}
}

// TestUnservableEnums_ReadsAnyValueThroughItsJSONForm verifies a schema that
// is no map, such as one a tool carries as a struct, is judged by the JSON a
// client is sent, and that a value with no object form carries nothing.
func TestUnservableEnums_ReadsAnyValueThroughItsJSONForm(t *testing.T) {
	type property struct {
		Enum []any `json:"enum"`
	}
	type schema struct {
		Properties map[string]property `json:"properties"`
	}
	got := UnservableEnums(schema{Properties: map[string]property{"level": {Enum: []any{10}}}})
	if want := []string{"properties/level"}; !reflect.DeepEqual(got, want) {
		t.Errorf("UnservableEnums(struct) = %v, want %v", got, want)
	}
	if scalar := UnservableEnums(42); scalar != nil {
		t.Errorf("UnservableEnums(42) = %v, want nil", scalar)
	}
}

// TestDropUnservableEnums_StatesTheValuesInTheDescription verifies the served
// form of each such enum: the enum goes, and the description names its values
// unless it already names every one of them, a number as a whole number so
// that 5 is not found in 50. A servable enum stays as it was.
func TestDropUnservableEnums_StatesTheValuesInTheDescription(t *testing.T) {
	for _, tc := range []struct {
		name string
		node map[string]any
		want map[string]any
	}{
		{
			name: "a description naming every value is kept",
			node: map[string]any{"type": "integer", "description": "Level (10=Guest, 20=Reporter)", "enum": []any{10, 20}},
			want: map[string]any{"type": "integer", "description": "Level (10=Guest, 20=Reporter)"},
		},
		{
			name: "a description missing a value gains the list",
			node: map[string]any{"description": "Level, 50=Owner", "enum": []any{5, 50}},
			want: map[string]any{"description": "Level, 50=Owner. One of: 5, 50."},
		},
		{
			name: "a description ending in a period gains a sentence",
			node: map[string]any{"description": "Inheritance type.", "enum": []any{0, 1}},
			want: map[string]any{"description": "Inheritance type. One of: 0, 1."},
		},
		{
			name: "no description becomes the list",
			node: map[string]any{"type": "integer", "enum": []any{10, 15}},
			want: map[string]any{"type": "integer", "description": "One of: 10, 15."},
		},
		{
			name: "an empty string and null are named in their JSON form",
			node: map[string]any{"description": "Status onTrack", "enum": []any{"onTrack", "", nil}},
			want: map[string]any{"description": "Status onTrack. One of: \"onTrack\", \"\", null."},
		},
		{
			name: "a null is never named by prose, even after a named number",
			node: map[string]any{"description": "Level 1", "enum": []any{1, nil}},
			want: map[string]any{"description": "Level 1. One of: 1, null."},
		},
		{
			name: "a servable enum stays",
			node: map[string]any{"description": "Sort", "enum": []any{"asc", "desc"}},
			want: map[string]any{"description": "Sort", "enum": []any{"asc", "desc"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropUnservableEnums(tc.node)
			if !reflect.DeepEqual(tc.node, tc.want) {
				t.Errorf("dropUnservableEnums() = %#v, want %#v", tc.node, tc.want)
			}
		})
	}
}

// TestWithoutUnservableEnums_LeavesTheSourceAsItWas verifies the copy the
// meta full mode serves: the source schema, which gitlab://tools and find
// keep reading, holds its enum afterwards, and a schema with nothing to drop
// is returned itself rather than copied.
func TestWithoutUnservableEnums_LeavesTheSourceAsItWas(t *testing.T) {
	source := map[string]any{"properties": map[string]any{"level": map[string]any{"enum": []any{10, 20}}}}
	served := withoutUnservableEnums(source)
	if got := UnservableEnums(served); got != nil {
		t.Errorf("served schema still carries %v", got)
	}
	if got := UnservableEnums(source); !reflect.DeepEqual(got, []string{"properties/level"}) {
		t.Errorf("source schema = %v, want its enum kept", got)
	}
	clean := map[string]any{"properties": map[string]any{"sort": map[string]any{"enum": []any{"asc"}}}}
	if got := withoutUnservableEnums(clean); reflect.ValueOf(got).Pointer() != reflect.ValueOf(clean).Pointer() {
		t.Error("a schema with nothing to drop was copied")
	}
}

// TestEnumValuesText_ValueWithNoJSONForm_FallsBackToItsGoForm verifies a
// member json.Marshal refuses, which an override can hold since it stores
// what it is given, is still named, in its Go form, rather than dropped or
// left as an empty slot between commas.
func TestEnumValuesText_ValueWithNoJSONForm_FallsBackToItsGoForm(t *testing.T) {
	if got, want := EnumValuesText([]any{1, complex(1, 2), "a"}), `1, (1+2i), "a"`; got != want {
		t.Errorf("EnumValuesText() = %q, want %q", got, want)
	}
}

// TestCompactParamsSchema_UnservableEnum_BecomesADescription verifies the
// compact meta definition, which keeps a property's type and enum and drops
// its description: an enum no client may be served becomes a description of
// its own naming the values, and a servable one is kept.
func TestCompactParamsSchema_UnservableEnum_BecomesADescription(t *testing.T) {
	compact := compactParamsSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"level": map[string]any{"type": "integer", "description": "Level (10=Guest)", "enum": []any{10, 20}},
			"sort":  map[string]any{"type": "string", "description": "Sort", "enum": []any{"asc", "desc"}},
		},
	})
	props, _ := compact["properties"].(map[string]any)
	want := map[string]any{
		"level": map[string]any{"type": "integer", "description": "One of: 10, 20."},
		"sort":  map[string]any{"type": "string", "enum": []any{"asc", "desc"}},
	}
	if !reflect.DeepEqual(props, want) {
		t.Errorf("compact properties = %#v, want %#v", props, want)
	}
}

// TestServedEnum_EdgeInputs_AreReadAsDocumented verifies the parts of the
// served projection no catalog schema reaches: an enum held in an array, a
// member of a properties map or of an anyOf list that is not a schema, which
// the walk passes over, and a description that names some of the values but
// not all of them.
func TestServedEnum_EdgeInputs_AreReadAsDocumented(t *testing.T) {
	t.Run("an enum held in an array", func(t *testing.T) {
		got, ok := enumValues([2]int{1, 2})
		if !ok || !reflect.DeepEqual(got, []any{1, 2}) {
			t.Errorf("enumValues([2]int) = %v, %v; want [1 2], true", got, ok)
		}
	})
	t.Run("members that are not schemas", func(t *testing.T) {
		schema := map[string]any{
			"properties": map[string]any{"open": true, "level": map[string]any{"enum": []any{1}}},
			"anyOf":      []any{true, map[string]any{"enum": []any{2}}},
		}
		got := UnservableEnums(schema)
		if len(got) != 2 {
			t.Errorf("UnservableEnums() = %v, want the two enums and nothing for the boolean members", got)
		}
	})
	t.Run("a description that names some values", func(t *testing.T) {
		if describesEveryValue("Either asc or something else", []any{"asc", "desc"}) {
			t.Error("describesEveryValue(asc only) = true, want false")
		}
	})
	t.Run("a description that names every value", func(t *testing.T) {
		if !describesEveryValue("Either asc or desc", []any{"asc", "desc"}) {
			t.Error("describesEveryValue(asc and desc) = false, want true")
		}
	})
	t.Run("an empty value no description names", func(t *testing.T) {
		if describesEveryValue("Either asc or nothing", []any{"asc", ""}) {
			t.Error("describesEveryValue(asc and the empty text) = true, want false")
		}
	})
}

// TestCompactParamsSchema_ListOfTypes_OpensOnlyAnObject verifies which property
// typed by a list of types keeps additionalProperties in the compact schema:
// one an object is among, and not one that takes a text or a null.
func TestCompactParamsSchema_ListOfTypes_OpensOnlyAnObject(t *testing.T) {
	compact := compactParamsSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"variables": map[string]any{"type": []any{"null", "object"}},
			"title":     map[string]any{"type": []any{"null", "string"}},
		},
	})
	props, _ := compact["properties"].(map[string]any)
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"variables", true},
		{"title", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			property, _ := props[tc.name].(map[string]any)
			if _, got := property["additionalProperties"]; got != tc.want {
				t.Errorf("%s states additionalProperties = %t, want %t: %v", tc.name, got, tc.want, property)
			}
		})
	}
}
