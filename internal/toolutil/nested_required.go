// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// nestedExemption is a member the input schema of some actions requires and
// that a call of theirs may leave out all the same: GitLab takes the call
// without it, the handler has an answer of its own for it, or a decision of
// ours lets it through.
type nestedExemption struct {
	actions []string
	// path names the member below the root, a list's entries as [].
	path   string
	reason string
}

// missingPositionBaseSHA lets a diff position through without its base_sha on
// the four actions that take one. GitLab's routes require it, the handlers
// send an empty one in its place, and a diff note may hold a blank one
// (app/models/diff_note.rb), so the calls that leave it out go on being sent.
// Remove this entry from [nestedRequiredExemptions] to refuse them instead.
var missingPositionBaseSHA = nestedExemption{
	actions: []string{
		"mr_review.discussion_create", "mr_review.draft_note_create", "mr_review.draft_note_update",
		"repository.commit_discussion_create",
	},
	path:   "position.base_sha",
	reason: "the handlers send an empty one in its place, which a diff note may hold",
}

// incompleteBatchLink is why neither member of a link of a batch is asked for.
const incompleteBatchLink = "the handler creates the links that are complete and names each other one among the failed, and refuses a list with no complete link itself"

// nestedRequiredExemptions are the members [MissingNestedParamsRefusal] does
// not ask for. Every entry has to answer a member the catalog requires, which
// TestEveryNestedRequiredParam_IsRefusedOrExempt in internal/tools holds.
var nestedRequiredExemptions = []nestedExemption{
	missingPositionBaseSHA,
	{
		actions: []string{"repository.commit_discussion_create"},
		path:    "position.position_type",
		reason:  "the handler sends text for it, GitLab's word for a comment on a line",
	},
	{
		actions: []string{"pipeline.create"},
		path:    "variables[].value",
		reason:  "GitLab requires neither member of a variable and its model checks the key alone (app/models/concerns/ci/has_variable.rb), so a variable without a value is an empty one",
	},
	{
		actions: []string{"snippet.project_update", "snippet.update"},
		path:    "files[].file_path",
		reason:  "GitLab names a file created without a path itself, and asks for the path of an update or a delete in its own words (app/models/snippet_input_action.rb)",
	},
	{actions: []string{"release.link_create_batch"}, path: "links[].name", reason: incompleteBatchLink},
	{actions: []string{"release.link_create_batch"}, path: "links[].url", reason: incompleteBatchLink},
}

// NestedParamsTakenMissing returns, sorted, each member a call may leave out
// although its action's input schema requires it, as the action's ID and the
// member's path ("pipeline.create variables[].value").
func NestedParamsTakenMissing() []string {
	var names []string
	for _, exemption := range nestedRequiredExemptions {
		for _, action := range exemption.actions {
			names = append(names, action+" "+exemption.path)
		}
	}
	slices.Sort(names)
	return names
}

// listEntries marks, in the path of a parameter, a list whose entries hold
// what the path goes on to name.
const listEntries = "[]"

// nestedParamsNamed is how many missing members one refusal names. A list
// can hold as many entries as a request body has room for, and the refusal
// goes back to the model and into the log line of the call. Register row
// RQB-010 declares this constant as one of its enforcement sites.
const nestedParamsNamed = 10

// MissingNestedParamsRefusal returns the tool error, prefixed with callName,
// that refuses params when an object they give, or an entry of a list, leaves
// out a member route's input schema requires of it, and nil for any other
// params. Both dispatchers check the required params of the root themselves;
// below it nothing did, since neither validates params against the schema, so
// the member was decoded as its zero and sent: a relative date with a unit
// and no amount asked for items from today on, and a job was played with an
// empty variable.
//
// The params are judged as the handler decodes them ([decodedParams]), with
// the aliases resolved and an object sent for a list taken as its one entry.
// Params that do not decode are left to the handler, which says why. A zero is
// a value, and so is a null for a text, which decodes to the empty text; a
// null for anything else is a member left out. An object or a list that is
// null or absent has no members to ask for, and a free-form map names none.
//
// Every key and every entry of the params is met once, however many keys the
// schema names or fill one field, since every call of every action comes
// through here and a request body has room for hundreds of thousands of them.
//
// Each dispatcher asks it where it asks [UnservableEnumRefusal]: before a
// person is asked to confirm the call, and before a safe-mode preview says it
// would run.
func MissingNestedParamsRefusal(callName string, route ActionRoute, params map[string]any) *mcp.CallToolResult {
	if !requiresBelow(route.InputSchema) {
		return nil
	}
	decoded, ok := decodedParams(route, params)
	if !ok {
		return nil
	}
	var check nestedParamCheck
	check.members("", newNestedSchema(route.ActionID, "", route.InputSchema), []map[string]any{decoded})
	if len(check.missing) == 0 {
		return nil
	}
	text := callName + ": missing required params: " + boundedNames(check.missing) + "."
	if len(check.unknown) > 0 {
		text += " Unknown params beside them: " + boundedNames(check.unknown) + "."
	}
	return ErrorResult(text + " Nothing was sent.")
}

// decodedParams returns the params of a call to route as its handler decodes
// them ([decodableParams]), and false for params that do not decode. The
// params of a route with no input type are read as they were sent.
func decodedParams(route ActionRoute, params map[string]any) (map[string]any, bool) {
	if route.InputType == nil {
		return stripReservedKeys(params), true
	}
	decoded, err := decodableParams(params, route.InputType)
	return decoded, err == nil
}

// requiresBelow reports whether schema requires a member of any object below
// its root, which most actions do not, so their params need no reading.
func requiresBelow(schema map[string]any) bool {
	properties, _ := schema["properties"].(map[string]any)
	for _, value := range properties {
		below, _ := value.(map[string]any)
		for below["items"] != nil {
			below, _ = below["items"].(map[string]any)
		}
		if len(requiredParamNames(below)) > 0 || requiresBelow(below) {
			return true
		}
	}
	return false
}

// boundedNames joins names, the first [nestedParamsNamed] of them.
func boundedNames(names []string) string {
	if len(names) > nestedParamsNamed {
		return strings.Join(names[:nestedParamsNamed], ", ") + " and more"
	}
	return strings.Join(names, ", ")
}

// nestedSchema is the schema of one value of an action's input, prepared once
// for a check that meets it in every entry of a list.
type nestedSchema struct {
	// action and path say whose input it is and where in it, a list's entries
	// as [], which is how an exemption names a member.
	action, path string
	schema       map[string]any
	properties   map[string]any
	// folded holds each property's name by its [foldedParamName].
	folded map[string]string
	// required are the members the check asks for, those an entry of
	// [nestedRequiredExemptions] lets the action leave out not among them.
	required []string
	// below holds what was prepared of the properties, and of the entries
	// under [listEntries].
	below map[string]*nestedSchema
}

// newNestedSchema prepares the schema of the value at path in the input of an
// action.
func newNestedSchema(action, path string, schema map[string]any) *nestedSchema {
	properties, _ := schema["properties"].(map[string]any)
	folded := make(map[string]string, len(properties))
	for name := range properties {
		folded[foldedParamName(name)] = name
	}
	return &nestedSchema{
		action: action, path: path, schema: schema, properties: properties, folded: folded,
		required: slices.DeleteFunc(requiredParamNames(schema), func(name string) bool {
			return slices.ContainsFunc(nestedRequiredExemptions, func(exemption nestedExemption) bool {
				return exemption.path == joinParamPath(path, name) && slices.Contains(exemption.actions, action)
			})
		}),
		below: map[string]*nestedSchema{},
	}
}

// foldedParamName returns the one spelling every name equal to name without
// regard to case ([strings.EqualFold]) has, which is how encoding/json matches
// a key to a field when no field has its exact name.
func foldedParamName(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}

// propertyNamed returns the name of the property a key fills, and false when
// it fills none.
func (s *nestedSchema) propertyNamed(key string) (string, bool) {
	if _, exact := s.properties[key]; exact {
		return key, true
	}
	name, known := s.folded[foldedParamName(key)]
	return name, known
}

// takesNull reports whether a null is a value for the property called name: it
// is for a text of any wording, which it leaves empty, and for nothing else,
// since the decoder would turn it into a number, a truth value or one of a set
// of values the caller never named.
func (s *nestedSchema) takesNull(name string) bool {
	property, _ := s.properties[name].(map[string]any)
	_, closed := property["enum"]
	return property["type"] == "string" && !closed
}

// emptiedByNull reports whether a null takes away what another key of the same
// object gave the property called name: it does from a list and from a pointer,
// whose type the schema gives with a null beside it, and the decoder leaves
// any other field as it was.
func (s *nestedSchema) emptiedByNull(name string) bool {
	return schemaPropertyHasType(s.properties[name], "array") || schemaPropertyHasType(s.properties[name], "null")
}

// property returns the schema of the property called name.
func (s *nestedSchema) property(name string) *nestedSchema {
	return s.prepared(name, joinParamPath(s.path, name), s.properties[name])
}

// entries returns the schema of the entries of the list s is, and one that
// names no member when it is none.
func (s *nestedSchema) entries() *nestedSchema {
	return s.prepared(listEntries, s.path+listEntries, s.schema["items"])
}

// prepared returns the schema below s kept under key, preparing it when it is
// first asked for.
func (s *nestedSchema) prepared(key, path string, value any) *nestedSchema {
	below, known := s.below[key]
	if !known {
		schema, _ := value.(map[string]any)
		below = newNestedSchema(s.action, path, schema)
		s.below[key] = below
	}
	return below
}

// nestedParamCheck walks the params of one call beside the input schema of its
// action and collects the required members its objects leave out, and the
// members beside those the schema does not name.
type nestedParamCheck struct {
	missing, unknown []string
}

// value judges what is given at path by the schema of what it is: the members
// of an object, and each entry of a list. There is more than one value when
// keys that differ in case alone fill one field, which the decoder does one
// after the other into the same place: two objects are then one object with
// the members of both, and the last of two lists says how many entries there
// are, each of them filled over the entry at its index in the lists before,
// back to the last empty one, which leaves nothing to fill over.
//
// A list is let go once it has no entry at the index, so every entry is met
// once however many keys fill the field.
func (c *nestedParamCheck) value(path string, schema *nestedSchema, values []any) {
	var objects []map[string]any
	var lists [][]any
	for _, value := range values {
		if object, isObject := value.(map[string]any); isObject {
			objects = append(objects, object)
			continue
		}
		list, _ := listValues(value)
		if len(list) == 0 {
			lists = nil
		}
		lists = append(lists, list)
	}
	if len(objects) > 0 {
		c.members(path, schema, objects)
		return
	}
	entries := schema.entries()
	for index := range lists[len(lists)-1] {
		if len(c.missing) > nestedParamsNamed {
			return
		}
		lists = slices.DeleteFunc(lists, func(list []any) bool { return index >= len(list) })
		if items := entriesAt(lists, index); len(items) > 0 {
			c.value(path+"["+strconv.Itoa(index)+"]", entries, items)
		}
	}
}

// entriesAt returns the entries at index, which every list has, that hold
// params. A null entry decodes to an object with every member at its zero, so
// it is judged as an empty one.
func entriesAt(lists [][]any, index int) []any {
	var items []any
	for _, list := range lists {
		item := list[index]
		if item == nil {
			item = map[string]any{}
		}
		if holdsParams(item) {
			items = append(items, item)
		}
	}
	return items
}

// holdsParams reports whether a value is an object or a list, the two that
// can hold members to judge. A list is a slice, whatever its elements: neither
// a decoded document nor the coercion of the params gives an array.
func holdsParams(value any) bool {
	kind := reflect.ValueOf(value).Kind()
	return kind == reflect.Map || kind == reflect.Slice
}

// members judges the object given at path, as the objects that fill it one
// after the other: the members the schema requires of it, except at the root,
// whose required params the dispatchers check, and then the value of each.
func (c *nestedParamCheck) members(path string, schema *nestedSchema, objects []map[string]any) {
	given := make(map[string]bool, len(schema.required))
	held := map[string][]any{}
	var unknown []string
	for _, object := range objects {
		var filling []string
		for key := range object {
			if _, known := schema.propertyNamed(key); known {
				filling = append(filling, key)
			} else {
				unknown = firstNames(unknown, key)
			}
		}
		// The params are written with their keys sorted before they are
		// decoded, so that is the order they fill one field in.
		slices.Sort(filling)
		for _, key := range filling {
			name, _ := schema.propertyNamed(key)
			value := object[key]
			if value == nil && schema.emptiedByNull(name) {
				delete(given, name)
				delete(held, name)
				continue
			}
			if value != nil || schema.takesNull(name) {
				given[name] = true
			}
			if holdsParams(value) {
				held[name] = append(held[name], value)
			}
		}
	}
	if path != "" {
		c.required(path, schema, given, unknown)
	}
	for _, name := range slices.Sorted(maps.Keys(held)) {
		c.value(joinParamPath(path, name), schema.property(name), held[name])
	}
}

// required collects the required members the object at path leaves out, and
// when there is one, the members it has that the schema does not name, since
// one of those is often the other misspelled.
func (c *nestedParamCheck) required(path string, schema *nestedSchema, given map[string]bool, unknown []string) {
	missing := slices.DeleteFunc(slices.Clone(schema.required), func(name string) bool { return given[name] })
	for _, name := range missing {
		c.missing = append(c.missing, joinParamPath(path, name))
	}
	if len(missing) == 0 || len(c.unknown) > nestedParamsNamed {
		return
	}
	for _, key := range unknown {
		c.unknown = append(c.unknown, joinParamPath(path, truncateRunes(key, refusedValueRunes)))
	}
}

// firstNames adds name to names, which are sorted and hold each once, and
// returns the first of them: one more than a refusal names, which is what says
// there are more.
func firstNames(names []string, name string) []string {
	at, held := slices.BinarySearch(names, name)
	if held || at > nestedParamsNamed {
		return names
	}
	names = slices.Insert(names, at, name)
	return names[:min(len(names), nestedParamsNamed+1)]
}
