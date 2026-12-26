// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"reflect"
	"testing"
)

// TestItemlessArrays_FindsEveryArrayThatDescribesNoElement verifies the paths
// the check reports, sorted: an array of its own type or of a list of types,
// at any depth, whose items are absent or no object, and never an array that
// describes its elements or a property merely named items.
func TestItemlessArrays_FindsEveryArrayThatDescribesNoElement(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"names":    map[string]any{"type": "array"},
			"nullable": map[string]any{"type": []any{"null", "array"}},
			"typed":    map[string]any{"type": []string{"null", "array"}},
			"anything": map[string]any{"type": "array", "items": true},
			"labels":   map[string]any{"type": []any{"null", "array"}, "items": map[string]any{"type": "string"}},
			"items":    map[string]any{"type": "string"},
			"count":    map[string]any{"type": []any{"null", "integer"}},
			"free":     map[string]any{"description": "any value"},
		},
		"$defs": map[string]any{"rules": map[string]any{"type": "array", "items": map[string]any{
			"properties": map[string]any{"ids": map[string]any{"type": "array"}},
		}}},
	}
	want := []string{
		"$defs/rules/items/properties/ids",
		"properties/anything",
		"properties/names",
		"properties/nullable",
		"properties/typed",
	}
	if got := ItemlessArrays(schema); !reflect.DeepEqual(got, want) {
		t.Errorf("ItemlessArrays() = %v, want %v", got, want)
	}
}

// TestItemlessArrays_ReadsAnyValueThroughItsJSONForm verifies a schema that
// is no map is judged by the JSON a client would be sent, and that a value
// that is no schema has nothing to report.
func TestItemlessArrays_ReadsAnyValueThroughItsJSONForm(t *testing.T) {
	type property struct {
		Type string `json:"type"`
	}
	type schema struct {
		Properties map[string]property `json:"properties"`
	}
	got := ItemlessArrays(schema{Properties: map[string]property{"names": {Type: "array"}, "title": {Type: "string"}}})
	if want := []string{"properties/names"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ItemlessArrays(struct) = %v, want %v", got, want)
	}
	if scalar := ItemlessArrays(42); scalar != nil {
		t.Errorf("ItemlessArrays(42) = %v, want nil", scalar)
	}
}
