// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// An enum a served input schema carries is a list of non-empty strings, and
// nothing else.
//
// Gemini's function declarations take a tool's schema either as JSON Schema
// (parametersJsonSchema) or as Gemini's own OpenAPI-style Schema (parameters),
// whose enum is "possible values of the element of Type.STRING". A client
// that maps an MCP tool onto parameters has its whole request refused with a
// 400 for an enum on an integer ("enum: only allowed for STRING type") and for
// an empty string in one ("enum[0]: cannot be empty"), so one such property
// among the tools it lists makes every call fail (issue 1508). The integer
// access levels, the health status that listed "" to clear it and the
// protected environment levels that listed null were the cases.
//
// The served projection therefore drops such an enum and states its values in
// the property's description, unless the description already names every one
// of them. The catalog keeps it: find, the gitlab://tools manifest and the
// site's tool reference read it as data, and the handler refuses a value
// outside it before it sends anything ([guardUnservableEnums]), since nothing
// a client is served states the set any longer.

// schemaMapKeywords are the keywords whose value is a map of subschemas, by
// name.
var schemaMapKeywords = []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"}

// schemaNodeKeywords are the keywords whose value is one subschema.
var schemaNodeKeywords = []string{"items", "additionalProperties", "unevaluatedProperties", "unevaluatedItems", "contains", "propertyNames", "not", "if", "then", "else"}

// schemaListKeywords are the keywords whose value is a list of subschemas.
var schemaListKeywords = []string{"allOf", "anyOf", "oneOf", "prefixItems", "items"}

// enumValues returns an enum keyword's value as a list, and false when it is
// not a list at all.
func enumValues(enum any) ([]any, bool) {
	switch typed := enum.(type) {
	case []any:
		return typed, true
	case []string:
		values := make([]any, len(typed))
		for i, value := range typed {
			values[i] = value
		}
		return values, true
	}
	rv := reflect.ValueOf(enum)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	values := make([]any, rv.Len())
	for i := range values {
		values[i] = rv.Index(i).Interface()
	}
	return values, true
}

// ServableEnum reports whether enum, the value of an enum keyword, can be
// served: a list whose every member is a non-empty string.
func ServableEnum(enum any) bool {
	values, ok := enumValues(enum)
	if !ok {
		return false
	}
	for _, value := range values {
		text, isString := value.(string)
		if !isString || text == "" {
			return false
		}
	}
	return true
}

// walkSchemaNodes calls visit on node and on every subschema below it, each
// with the path that reaches it from the root, written as a JSON pointer
// without its leading slash. It descends by keyword, so a property that
// happens to be named enum or items is a name and never mistaken for the
// keyword.
func walkSchemaNodes(node map[string]any, path string, visit func(node map[string]any, path string)) {
	visit(node, path)
	join := func(parts ...string) string {
		if path == "" {
			return strings.Join(parts, "/")
		}
		return path + "/" + strings.Join(parts, "/")
	}
	for _, keyword := range schemaMapKeywords {
		children, _ := node[keyword].(map[string]any)
		for name, child := range children {
			if childNode, ok := child.(map[string]any); ok {
				walkSchemaNodes(childNode, join(keyword, name), visit)
			}
		}
	}
	for _, keyword := range schemaNodeKeywords {
		if child, ok := node[keyword].(map[string]any); ok {
			walkSchemaNodes(child, join(keyword), visit)
		}
	}
	for _, keyword := range schemaListKeywords {
		children, _ := node[keyword].([]any)
		for i, child := range children {
			if childNode, ok := child.(map[string]any); ok {
				walkSchemaNodes(childNode, join(keyword, strconv.Itoa(i)), visit)
			}
		}
	}
}

// UnservableEnums returns, sorted, the path of every subschema of schema
// whose enum is not a list of non-empty strings ([ServableEnum]), and nil
// when there is none. It reads a map as it is and any other value, such as a
// compiled schema, through its JSON form, so it judges what a client is sent.
func UnservableEnums(schema any) []string {
	root, ok := schema.(map[string]any)
	if !ok {
		root = schemaMapCopy(schema)
	}
	if root == nil {
		return nil
	}
	var found []string
	walkSchemaNodes(root, "", func(node map[string]any, path string) {
		if enum, has := node["enum"]; has && !ServableEnum(enum) {
			found = append(found, path)
		}
	})
	slices.Sort(found)
	return found
}

// dropUnservableEnums deletes, in schema, which the caller owns, every enum
// [ServableEnum] refuses, and states its values in the description of the
// subschema that carried it ([describeEnumValues]).
func dropUnservableEnums(schema map[string]any) {
	walkSchemaNodes(schema, "", func(node map[string]any, _ string) {
		enum, has := node["enum"]
		if !has || ServableEnum(enum) {
			return
		}
		delete(node, "enum")
		values, _ := enumValues(enum)
		description, _ := node["description"].(string)
		node["description"] = describeEnumValues(description, values)
	})
}

// withoutUnservableEnums returns schema itself when it serves no enum
// [ServableEnum] refuses, and otherwise a copy without them, with the values
// in the descriptions; schema is left as it was. The copy is derived once per
// process for a shared schema (see [DeriveSchema]).
func withoutUnservableEnums(schema map[string]any) map[string]any {
	if len(UnservableEnums(schema)) == 0 {
		return schema
	}
	derived := DeriveSchema(schema, "served-enums", func() any {
		trimmed := cloneSchemaMap(schema)
		dropUnservableEnums(trimmed)
		return trimmed
	})
	trimmed, _ := derived.(map[string]any)
	return trimmed
}

// describeEnumValues returns description with a sentence naming values
// appended, or description as it is when it already names every one of them.
func describeEnumValues(description string, values []any) string {
	if describesEveryValue(description, values) {
		return description
	}
	sentence := "One of: " + EnumValuesText(values) + "."
	trimmed := strings.TrimSpace(description)
	switch {
	case trimmed == "":
		return sentence
	case strings.HasSuffix(trimmed, "."):
		return trimmed + " " + sentence
	default:
		return trimmed + ". " + sentence
	}
}

// EnumValuesText renders the members of an enum the way a description and a
// refusal name them: each in its JSON form, a string quoted, separated by
// commas.
func EnumValuesText(values []any) string {
	rendered := make([]string, 0, len(values))
	for _, value := range values {
		rendered = append(rendered, enumValueText(value))
	}
	return strings.Join(rendered, ", ")
}

// enumValueText renders one value in its JSON form.
func enumValueText(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

// describesEveryValue reports whether description names every member of
// values: a number as a whole number, so 5 is not found in 50, and a string
// as it is. An empty string and null are never named by prose, so a list
// holding one is never described.
func describesEveryValue(description string, values []any) bool {
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			if typed == "" || !strings.Contains(description, typed) {
				return false
			}
		case nil:
			return false
		default:
			number := regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(enumValueText(typed)) + `($|[^0-9])`)
			if !number.MatchString(description) {
				return false
			}
		}
	}
	return true
}
