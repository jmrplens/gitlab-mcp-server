// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

// enumGuardInput is a typed input with an integer level, a list of levels,
// a list of rules each carrying a level, and a level a caller must give.
type enumGuardInput struct {
	Level    *int            `json:"level,omitempty"`
	Required int             `json:"required_level" jsonschema:"Required level,required"`
	Levels   []int           `json:"levels,omitempty"`
	Rules    []enumGuardRule `json:"rules,omitempty"`
	Sort     string          `json:"sort,omitempty"`
}

// enumGuardRule is one entry of [enumGuardInput.Rules].
type enumGuardRule struct {
	Level *int `json:"level,omitempty"`
	User  *int `json:"user_id,omitempty"`
}

// enumGuardRoute returns a route over [enumGuardInput] whose schema states
// the integer sets the catalog would, with a handler that counts its calls.
func enumGuardRoute(calls *atomic.Int64) ActionRoute {
	route := RouteFunc(func(_ context.Context, input enumGuardInput) (enumGuardInput, error) {
		calls.Add(1)
		return input, nil
	})
	route.InputSchema = specInputSchema(route.InputSchema, []InputSchemaOverride{
		SchemaPropertyOverride("level", map[string]any{"enum": []any{10, 20, 30}}),
		SchemaPropertyOverride("required_level", map[string]any{"enum": []any{10, 20}}),
		SchemaItemsOverride("levels", map[string]any{"enum": []any{10, 20}}),
		SchemaPropertyOverride("rules.level", map[string]any{"enum": []any{20, 40}}),
		SchemaPropertyOverride("sort", map[string]any{"enum": []any{"asc", "desc"}}),
	})
	return route
}

// TestGuardUnservableEnums_RefusesAValueOutsideTheSet verifies the handler a
// spec builds refuses, before the handler it wraps runs, a value outside an
// enum no served schema carries, wherever the enum sits, and names the
// parameter, the value and the set, offering to leave out a parameter its
// object does not require. A value in the set, a null, the decoder's spelling
// of a number and a servable enum it leaves to the schema all reach the
// handler (issue 1508).
func TestGuardUnservableEnums_RefusesAValueOutsideTheSet(t *testing.T) {
	var calls atomic.Int64
	spec := NewActionSpec("guarded", enumGuardRoute(&calls), ActionSpecOptions{})
	for _, tc := range []struct {
		name   string
		params map[string]any
		refuse string
	}{
		{"a level in the set", map[string]any{"required_level": 10, "level": 20}, ""},
		{"a level as a float", map[string]any{"required_level": 10.0, "level": float64(30)}, ""},
		{"a level spelled as a string", map[string]any{"required_level": "20", "level": "10"}, ""},
		{"a level as a JSON number", map[string]any{"required_level": json.Number("10")}, ""},
		{"a null level", map[string]any{"required_level": 10, "level": nil}, ""},
		{"a list and rules in the set", map[string]any{"required_level": 10, "levels": []any{10, 20}, "rules": []any{map[string]any{"level": 40}, map[string]any{"user_id": 5, "level": nil}}}, ""},
		{"a sort the schema holds", map[string]any{"required_level": 10, "sort": "sideways"}, ""},
		{"an optional level outside the set", map[string]any{"required_level": 10, "level": 35}, "level is 35, which is not one of the values it takes. Send one of 10, 20, 30, or omit level"},
		{"a required level outside the set", map[string]any{"required_level": 15}, "required_level is 15, which is not one of the values it takes. Send one of 10, 20"},
		{"a list item outside the set", map[string]any{"required_level": 10, "levels": []any{10, 50}}, "levels[1] is 50, which is not one of the values it takes. Send one of 10, 20"},
		{"a rule's level outside the set", map[string]any{"required_level": 10, "rules": []any{map[string]any{"level": 40}, map[string]any{"level": 30}}}, "rules[1].level is 30, which is not one of the values it takes. Send one of 20, 40, or omit rules[1].level"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			_, err := spec.Route.Handler(context.Background(), tc.params)
			if tc.refuse == "" {
				if err != nil {
					t.Fatalf("Handler(%v) error = %v, want none", tc.params, err)
				}
				if calls.Load() != 1 {
					t.Errorf("handler ran %d times, want once", calls.Load())
				}
				return
			}
			if _, validation := errors.AsType[*ParamValidationError](err); !validation {
				t.Fatalf("Handler(%v) error = %v, want a ParamValidationError", tc.params, err)
			}
			if want := "invalid params for this action: " + tc.refuse; err.Error() != want {
				t.Errorf("Handler(%v) error = %q, want %q", tc.params, err, want)
			}
			if calls.Load() != 0 {
				t.Errorf("handler ran %d times before the refusal, want none", calls.Load())
			}
		})
	}
}

// TestGuardUnservableEnums_WrapsOnceAndOnlyWhenNeeded verifies a route with
// no such enum keeps its own handler, and that a spec rebuilt from a guarded
// route, as CloneActionSpec and the catalog's projections rebuild them, is
// not wrapped a second time. A route without a handler is left alone.
func TestGuardUnservableEnums_WrapsOnceAndOnlyWhenNeeded(t *testing.T) {
	plain := RouteFunc(func(_ context.Context, input enumGuardRule) (enumGuardRule, error) { return input, nil })
	if got := guardUnservableEnums(plain); funcIdentity(got.Handler) != funcIdentity(plain.Handler) || got.enumGuarded {
		t.Error("a route with no unservable enum had its handler wrapped")
	}
	var calls atomic.Int64
	guarded := NewActionSpec("guarded", enumGuardRoute(&calls), ActionSpecOptions{})
	if !guarded.Route.enumGuarded {
		t.Fatal("a route with an integer enum was not guarded")
	}
	rebuilt := CloneActionSpec(guarded)
	if funcIdentity(rebuilt.Route.Handler) != funcIdentity(guarded.Route.Handler) {
		t.Error("a spec rebuilt from a guarded route wrapped its handler again")
	}
	if err := ValidateRouteBinding(guarded.Route); err != nil {
		t.Errorf("ValidateRouteBinding() = %v", err)
	}
	empty := ActionRoute{InputSchema: map[string]any{"properties": map[string]any{"level": map[string]any{"enum": []any{1}}}}}
	if got := guardUnservableEnums(empty); got.Handler != nil || got.enumGuarded {
		t.Error("a route with no handler was wrapped")
	}
}

// TestGuardUnservableEnums_UntypedRoute_JudgesTheParamsAsSent verifies a
// route with no input type, which no decoder coerces for, is judged on its
// params as they came, reserved keys aside, and that params the decoder of a
// typed route cannot read are left to that handler, which says why.
func TestGuardUnservableEnums_UntypedRoute_JudgesTheParamsAsSent(t *testing.T) {
	var calls atomic.Int64
	untyped := Route(func(_ context.Context, _ map[string]any) (any, error) {
		calls.Add(1)
		return "ok", nil
	})
	untyped.InputSchema = map[string]any{"properties": map[string]any{"level": map[string]any{"enum": []any{1, 2}}}}
	route := guardUnservableEnums(untyped)
	if _, err := route.Handler(context.Background(), map[string]any{"level": 3, "confirm": true}); err == nil {
		t.Error("an untyped route took a level outside its set")
	}
	if _, err := route.Handler(context.Background(), map[string]any{"level": 2, "confirm": true}); err != nil || calls.Load() != 1 {
		t.Errorf("an untyped route refused a level in its set: %v, %d calls", err, calls.Load())
	}

	typed := guardUnservableEnums(enumGuardRoute(&calls))
	calls.Store(0)
	_, err := typed.Handler(context.Background(), map[string]any{"required_level": "ten"})
	if err == nil || !strings.Contains(err.Error(), "must be an integer") {
		t.Errorf("params the decoder refuses = %v, want the decoder's own refusal", err)
	}
}

// TestEnumAccepts_ComparesNumbersAsNumbers pins the comparison the guard
// makes: numbers of any Go type and the strings that spell one compare by
// value, and anything else by equality, so a string member is never matched
// by a number.
func TestEnumAccepts_ComparesNumbersAsNumbers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []any
		value  any
		want   bool
	}{
		{"int against int64", []any{int64(30)}, 30, true},
		{"float32 against int", []any{30}, float32(30), true},
		{"int32 against int", []any{30}, int32(30), true},
		{"a spelled number", []any{30}, " 30 ", true},
		{"a different number", []any{30}, 31, false},
		{"a string member", []any{"onTrack"}, "onTrack", true},
		{"a number against a string member", []any{"30"}, 30, false},
		{"a word against a number member", []any{30}, "thirty", false},
		{"a boolean", []any{true}, true, true},
		{"a malformed JSON number", []any{1}, json.Number("x"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := enumAccepts(tc.values, tc.value); got != tc.want {
				t.Errorf("enumAccepts(%v, %#v) = %t, want %t", tc.values, tc.value, got, tc.want)
			}
		})
	}
}
