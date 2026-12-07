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
// accepts it. A null is a value the call leaves out, which no enum is asked
// about. A list whose items carry a rule has each item judged.
func (rule *enumRule) refuse(path string, value any) error {
	if value == nil {
		return nil
	}
	if rule.values != nil && !enumAccepts(rule.values, value) {
		omit := ""
		if rule.optional {
			omit = ", or omit " + path
		}
		return fmt.Errorf("%s is %s, which is not one of the values it takes. Send one of %s%s", path, enumValueText(value), EnumValuesText(withoutNull(rule.values)), omit)
	}
	if rule.properties != nil {
		if object, ok := value.(map[string]any); ok {
			for _, name := range slices.Sorted(maps.Keys(rule.properties)) {
				if err := rule.properties[name].refuse(joinParamPath(path, name), object[name]); err != nil {
					return err
				}
			}
		}
	}
	if rule.items != nil {
		if list, ok := listValues(value); ok {
			for i, item := range list {
				if err := rule.items.refuse(path+"["+strconv.Itoa(i)+"]", item); err != nil {
					return err
				}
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

// enumNumber returns value as a number, for a number of any Go type and for
// a string that spells one, and false for anything else.
func enumNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return number, err == nil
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
