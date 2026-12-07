// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// enumRule is what the catalog's input schema of an action says about the
// values a call may give, reduced to the enums no served schema carries
// ([ServableEnum]): the values of the node itself, and the rules of the
// properties and items below it that hold one. A node with nothing of the
// kind beneath it has no rule.
type enumRule struct {
	values []any
	// optional is set on the rule of a property its object does not require,
	// which a refusal offers to leave out.
	optional   bool
	properties map[string]*enumRule
	items      *enumRule
}

// unservableEnumRule returns the rule of node, or nil when no enum at node or
// below it is one the served projection drops. It reads the properties of an
// object and the items of a list, which is where every such enum of the
// catalog sits; one placed anywhere else is caught by
// TestEveryUnservableEnum_IsRefusedByTheHandlerBeforeAnyRequest in
// internal/tools, which drives every one the catalog states.
func unservableEnumRule(node map[string]any) *enumRule {
	rule := &enumRule{}
	empty := true
	if enum, has := node["enum"]; has && !ServableEnum(enum) {
		rule.values, _ = enumValues(enum)
		empty = false
	}
	properties, _ := node["properties"].(map[string]any)
	required := requiredParamNames(node)
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		child, ok := properties[name].(map[string]any)
		if !ok {
			continue
		}
		if childRule := unservableEnumRule(child); childRule != nil {
			if rule.properties == nil {
				rule.properties = make(map[string]*enumRule)
			}
			childRule.optional = !slices.Contains(required, name)
			rule.properties[name] = childRule
			empty = false
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		if rule.items = unservableEnumRule(items); rule.items != nil {
			empty = false
		}
	}
	if empty {
		return nil
	}
	return rule
}

// refuse returns the refusal of value, given at path, or nil when the rule
// accepts it. A null property is a value the call leaves out, which no enum
// is asked about. A list whose items carry a rule has each item judged,
// a null one included ([enumRule.refuseItem]).
func (rule *enumRule) refuse(path string, value any) error {
	if value == nil {
		return nil
	}
	if rule.values != nil && !enumAccepts(rule.values, value) {
		omit := ""
		if rule.optional {
			omit = ", or omit " + path
		}
		return fmt.Errorf("%s is %s, which is not one of the values it takes. Send one of %s%s", path, refusedValueText(value), EnumValuesText(withoutNull(rule.values)), omit)
	}
	if rule.properties != nil {
		if object, ok := value.(map[string]any); ok {
			if err := rule.refuseProperties(path, object); err != nil {
				return err
			}
		}
	}
	if rule.items != nil {
		if list, ok := listValues(value); ok {
			for i, item := range list {
				if err := rule.items.refuseItem(path+"["+strconv.Itoa(i)+"]", item); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// refusedValueRunes is the most of a refused scalar's rendering a refusal
// repeats.
const refusedValueRunes = 64

// refusedValueText names value, a value a refusal turns down, without
// repeating more of it than a caller needs to recognize it: an object or a
// list by its kind alone, a string cut to [refusedValueRunes] runes before it
// is quoted, and any other scalar's JSON form cut to as many. The dynamic and
// meta surfaces check no schema type, so an object of several megabytes sent
// for an integer reaches the guard as it was sent, and the refusal goes back
// to the model and into the log line of the call. The path it is named at
// needs no such bound: each key on it is matched to a property's name without
// regard to case, which keeps it the length of that name.
func refusedValueText(value any) string {
	if text, isString := value.(string); isString {
		return enumValueText(truncateRunes(text, refusedValueRunes))
	}
	switch reflect.ValueOf(value).Kind() {
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.Slice, reflect.Array:
		return "a list"
	}
	return truncateRunes(enumValueText(value), refusedValueRunes)
}

// refuseItem returns the refusal of item, an element of a list given at path,
// or nil when the rule accepts it. Unlike a property, a null element is not a
// value the call leaves out: the decoder turns it into the zero value of the
// list's element type, 0 for a list of integers, and the handler sends that,
// so a null element is judged against the values like any other, and
// accepted only when they list null.
func (rule *enumRule) refuseItem(path string, item any) error {
	if item == nil && rule.values != nil && !slices.Contains(rule.values, nil) {
		return fmt.Errorf("%s is null, which is not one of the values it takes. Send one of %s", path, EnumValuesText(withoutNull(rule.values)))
	}
	return rule.refuse(path, item)
}

// refuseProperties judges each key of object that names a property with a
// rule, named in the refusal as the call spelled it. A key is matched to its
// property without regard to case, because that is how encoding/json fills
// the handler's input: a key such as ACCESS_LEVEL decodes into access_level
// and reaches GitLab, and DisallowUnknownFields does not refuse it, so a
// guard reading the exact name alone would let any other spelling through.
func (rule *enumRule) refuseProperties(path string, object map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(object)) {
		for _, name := range slices.Sorted(maps.Keys(rule.properties)) {
			if !strings.EqualFold(key, name) {
				continue
			}
			if err := rule.properties[name].refuse(joinParamPath(path, key), object[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

// listValues returns value as a list when it is one, of whatever element type
// the decoder's coercion left it, and false for a string or any other value.
func listValues(value any) ([]any, bool) {
	if _, isString := value.(string); isString {
		return nil, false
	}
	return enumValues(value)
}

// joinParamPath names a property below the parameter at path.
func joinParamPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// withoutNull returns values without null, which a refusal does not offer:
// a null is the parameter left out, which needs no value named.
func withoutNull(values []any) []any {
	return slices.DeleteFunc(slices.Clone(values), func(value any) bool { return value == nil })
}

// enumAccepts reports whether value is a member of values: a value compares
// with a number member as a number, so 30, 30.0 and "30", which the decoder
// turns into the same integer, are one value, and with any other member as
// it is, so a string member is never matched by a number.
func enumAccepts(values []any, value any) bool {
	number, isNumber := enumNumber(value)
	for _, member := range values {
		if _, isString := member.(string); !isString && isNumber {
			if memberNumber, ok := enumNumber(member); ok && memberNumber == number {
				return true
			}
			continue
		}
		if reflect.DeepEqual(member, value) {
			return true
		}
	}
	return false
}

// enumNumber returns value as a number, for a number of any Go kind, signed,
// unsigned or floating (the decoder turns a string sent to an unsigned field
// into a uint64), and for a string that spells one, and false for anything
// else.
func enumNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return number, err == nil
	}
	// A nil value reflects as the zero Value, which is none of the three.
	rv := reflect.ValueOf(value)
	switch {
	case rv.CanInt():
		return float64(rv.Int()), true
	case rv.CanUint():
		return float64(rv.Uint()), true
	case rv.CanFloat():
		return rv.Float(), true
	}
	return 0, false
}

// guardUnservableEnums returns route with its handler refusing, before it
// runs, a call whose params give a value outside an enum of route's input
// schema that the served projection drops ([ServableEnum]). Such an enum
// reaches no client as a constraint: the individual tool and the meta
// definitions state its values in prose, and the dynamic surface validates
// nothing against a schema, so the handler is the one place every surface
// reaches. The params are judged as the handler decodes them
// ([decodableParams]), aliases resolved and numbers coerced; params that do
// not decode are left to the handler, which says why. A route whose schema
// holds no such enum is returned as it is.
func guardUnservableEnums(route ActionRoute) ActionRoute {
	if route.enumGuarded || route.Handler == nil || route.InputSchema == nil {
		return route
	}
	rule := unservableEnumRule(route.InputSchema)
	if rule == nil {
		return route
	}
	target := route.InputType
	route.enumGuarded = true
	return route.WrapHandler(func(next ActionFunc) ActionFunc {
		return func(ctx context.Context, params map[string]any) (any, error) {
			if err := refuseUnservableEnumValues(rule, target, params); err != nil {
				return nil, err
			}
			return next(ctx, params)
		}
	})
}

// UnservableEnumRefusal returns the tool error, prefixed with callName, that
// refuses params when they give a value outside an enum of route's input
// schema that the served projection drops, in the words of the enum guard of
// route's handler ([guardUnservableEnums]), and nil for any other params.
// Each dispatcher asks it before it answers a write with a safe-mode preview
// or asks a person to confirm one, since neither of those runs the handler
// the guard sits in: the preview would say a call would run that the handler
// refuses, and the confirmation would ask a person to approve one. The
// handler keeps its guard, which holds a call that reaches it any other way.
func UnservableEnumRefusal(callName string, route ActionRoute, params map[string]any) *mcp.CallToolResult {
	if err := unservableEnumRefusal(route, params); err != nil {
		return ErrorResult(callName + ": " + err.Error())
	}
	return nil
}

// unservableEnumRefusal returns the refusal the enum guard of route's handler
// makes of params, as a [ParamValidationError], or nil when it makes none.
func unservableEnumRefusal(route ActionRoute, params map[string]any) error {
	if route.InputSchema == nil {
		return nil
	}
	rule := unservableEnumRule(route.InputSchema)
	if rule == nil {
		return nil
	}
	return refuseUnservableEnumValues(rule, route.InputType, params)
}

// refuseUnservableEnumValues applies rule to params as a value of target
// decodes them, and returns the refusal as a [ParamValidationError], which
// every surface answers as a tool error the caller can correct.
func refuseUnservableEnumValues(rule *enumRule, target reflect.Type, params map[string]any) error {
	decoded := stripReservedKeys(params)
	if target != nil {
		// Params that do not decode are the handler's to refuse, in its
		// own words, so the guard judges only params that do.
		coerced, decodeErr := decodableParams(params, target)
		if decodeErr != nil {
			return nil //nolint:nilerr // the handler refuses undecodable params itself
		}
		decoded = coerced
	}
	if err := rule.refuse("", decoded); err != nil {
		return newParamValidationError(invalidActionParamsError, err)
	}
	return nil
}
