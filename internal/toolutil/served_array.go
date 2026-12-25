// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "slices"

// An array a served input schema carries says what its elements are, in an
// items object.
//
// JSON Schema reads an array without items as a list of anything, and the
// function calling of OpenAI and of Gemini refuses one ("array schema missing
// items", "items: missing field") for the whole request, so one such property
// among the tools a client lists makes every call of it fail. A schema
// reflected from a Go type always has its items; one written by hand can lack
// them.

// ItemlessArrays returns, sorted, the path of every subschema of schema that
// takes an array and has no items object, and nil when there is none. It reads
// a map as it is and any other value, such as a compiled schema, through its
// JSON form, so it judges what a client is sent.
func ItemlessArrays(schema any) []string {
	root, ok := schema.(map[string]any)
	if !ok {
		root = schemaMapCopy(schema)
	}
	if root == nil {
		return nil
	}
	var found []string
	walkSchemaNodes(root, "", func(node map[string]any, path string) {
		if _, described := node["items"].(map[string]any); !described && takesArray(node) {
			found = append(found, path)
		}
	})
	slices.Sort(found)
	return found
}

// takesArray reports whether the type of node is array, alone or in a list of
// types.
func takesArray(node map[string]any) bool {
	declared, isList := enumValues(node["type"])
	if !isList {
		return node["type"] == "array"
	}
	return slices.Contains(declared, any("array"))
}
