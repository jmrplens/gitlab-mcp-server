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
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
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
// handler (issue 1508). A key that differs from the property's name only in
// case, which encoding/json decodes into the field, is judged as that
// property, at the top and below it.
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
		// A null element of a list of integers decodes to 0, which the
		// handler would send, so it is no value left out but one outside the set.
		{"a null list item", map[string]any{"required_level": 10, "levels": []any{10, nil}}, "levels[1] is null, which is not one of the values it takes. Send one of 10, 20"},
		{"a rule's level outside the set", map[string]any{"required_level": 10, "rules": []any{map[string]any{"level": 40}, map[string]any{"level": 30}}}, "rules[1].level is 30, which is not one of the values it takes. Send one of 20, 40, or omit rules[1].level"},
		// encoding/json fills a field from a key in any case, so a key in
		// another case is judged as the property it decodes into.
		{"a level in another case in the set", map[string]any{"required_level": 10, "LEVEL": 20}, ""},
		{"a level in another case outside the set", map[string]any{"required_level": 10, "LEVEL": 35}, "LEVEL is 35, which is not one of the values it takes. Send one of 10, 20, 30, or omit LEVEL"},
		{"a required level in another case outside the set", map[string]any{"Required_Level": 15}, "Required_Level is 15, which is not one of the values it takes. Send one of 10, 20"},
		{"a rule's level in another case outside the set", map[string]any{"required_level": 10, "rules": []any{map[string]any{"Level": 30}}}, "rules[0].Level is 30, which is not one of the values it takes. Send one of 20, 40, or omit rules[0].Level"},
		{"a level beside the same key in another case", map[string]any{"required_level": 10, "level": 20, "Level": 35}, "Level is 35, which is not one of the values it takes. Send one of 10, 20, 30, or omit Level"},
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
	empty := ActionRoute{InputSchema: map[string]any{"properties": map[string]any{"level": map[string]any{"enum": []any{1}}}}}
	if got := guardUnservableEnums(empty); got.Handler != nil || got.enumGuarded {
		t.Error("a route with no handler was wrapped")
	}
}

// TestGuardUnservableEnums_BoundRoute_KeepsTheGuardAcrossRebinding verifies
// the guard of a route that captured a client survives BindTo, which is how
// HTTP mode serves one shared catalog to every credential: the route stays
// consistent with its binder, and the handler rebuilt for another client
// refuses a value outside the set before the handler it wraps runs, and
// passes a value in the set to that handler under the other client.
func TestGuardUnservableEnums_BoundRoute_KeepsTheGuardAcrossRebinding(t *testing.T) {
	clientA, clientB := &gitlabclient.Client{}, &gitlabclient.Client{}
	var calls atomic.Int64
	var seen atomic.Pointer[gitlabclient.Client]
	route := RouteAction(clientA, func(_ context.Context, client *gitlabclient.Client, input enumGuardInput) (enumGuardInput, error) {
		calls.Add(1)
		seen.Store(client)
		return input, nil
	})
	route.InputSchema = specInputSchema(route.InputSchema, []InputSchemaOverride{
		SchemaPropertyOverride("required_level", map[string]any{"enum": []any{10, 20}}),
	})
	guarded := NewActionSpec("guarded", route, ActionSpecOptions{})
	if !guarded.Route.enumGuarded || guarded.Route.Bind == nil {
		t.Fatalf("guarded route: enumGuarded = %t, has binder = %t, want both", guarded.Route.enumGuarded, guarded.Route.Bind != nil)
	}
	if err := ValidateRouteBinding(guarded.Route); err != nil {
		t.Errorf("ValidateRouteBinding(guarded) = %v", err)
	}

	bound := guarded.Route.BindTo(clientB)
	if err := ValidateRouteBinding(bound); err != nil {
		t.Errorf("ValidateRouteBinding(bound) = %v", err)
	}
	_, err := bound.Handler(context.Background(), map[string]any{"required_level": 15})
	if _, validation := errors.AsType[*ParamValidationError](err); !validation {
		t.Fatalf("rebound Handler(required_level 15) error = %v, want a ParamValidationError", err)
	}
	if want := "invalid params for this action: required_level is 15, which is not one of the values it takes. Send one of 10, 20"; err.Error() != want {
		t.Errorf("rebound Handler(required_level 15) error = %q, want %q", err, want)
	}
	if calls.Load() != 0 {
		t.Errorf("handler ran %d times before the rebound refusal, want none", calls.Load())
	}
	if _, err = bound.Handler(context.Background(), map[string]any{"required_level": 20}); err != nil {
		t.Fatalf("rebound Handler(required_level 20) error = %v, want none", err)
	}
	if calls.Load() != 1 || seen.Load() != clientB {
		t.Errorf("rebound handler ran %d times under %p, want once under client B %p", calls.Load(), seen.Load(), clientB)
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
	// A property whose schema is not an object (x, the boolean schema true)
	// carries no rule and does not stop the rules of the others being built.
	untyped.InputSchema = map[string]any{"properties": map[string]any{
		"x":               true,
		"level":           map[string]any{"enum": []any{1, 2}},
		"levels":          map[string]any{"type": "array", "items": map[string]any{"enum": []any{10, 20}}},
		"nullable_levels": map[string]any{"type": "array", "items": map[string]any{"enum": []any{nil, 10}}},
	}}
	route := guardUnservableEnums(untyped)
	if !route.enumGuarded {
		t.Fatal("an untyped route with an integer enum beside a boolean schema was not guarded")
	}
	if _, err := route.Handler(context.Background(), map[string]any{"level": 3, "confirm": true}); err == nil {
		t.Error("an untyped route took a level outside its set")
	}
	if _, err := route.Handler(context.Background(), map[string]any{"level": 2, "confirm": true}); err != nil || calls.Load() != 1 {
		t.Errorf("an untyped route refused a level in its set: %v, %d calls", err, calls.Load())
	}
	// No decoder turns a string into a list on an untyped route, so a string
	// where a list of levels belongs is the handler's to read, never judged
	// character by character as if it were the list.
	if _, err := route.Handler(context.Background(), map[string]any{"levels": "10"}); err != nil || calls.Load() != 2 {
		t.Errorf("an untyped route judged a string sent for a list: %v, %d calls", err, calls.Load())
	}
	if _, err := route.Handler(context.Background(), map[string]any{"levels": []any{10, 30}}); err == nil {
		t.Error("an untyped route took a list item outside its set")
	}
	// A null element is judged like any other, so a set that lists null
	// takes it and one that does not refuses it.
	if _, err := route.Handler(context.Background(), map[string]any{"nullable_levels": []any{10, nil}}); err != nil || calls.Load() != 3 {
		t.Errorf("an untyped route refused a null list item its set lists: %v, %d calls", err, calls.Load())
	}
	if _, err := route.Handler(context.Background(), map[string]any{"levels": []any{nil}}); err == nil {
		t.Error("an untyped route took a null list item its set does not list")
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
		// The decoder turns a string sent to an unsigned field into a uint64.
		{"uint64 against int", []any{30}, uint64(30), true},
		{"a different uint64", []any{30}, uint64(31), false},
		{"int8 against uint", []any{uint(30)}, int8(30), true},
		{"int16 against float64", []any{float64(30)}, int16(30), true},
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

// TestRefusedValueText_NamesAContainerByItsKindAndCutsAScalar verifies a
// refusal names an object or a list by its kind alone and repeats at most
// refusedValueRunes runes of a scalar, a string still quoted after the cut,
// so a value of several megabytes is never echoed back whole.
func TestRefusedValueText_NamesAContainerByItsKindAndCutsAScalar(t *testing.T) {
	long := strings.Repeat("é", refusedValueRunes+10)
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"an object", map[string]any{"padding": strings.Repeat("x", 1<<20)}, "an object"},
		{"a typed map", map[string]int{"a": 1}, "an object"},
		{"a struct", struct{ A int }{A: 1}, "an object"},
		{"a list", []any{1, 2, 3}, "a list"},
		{"a typed list", []int{1}, "a list"},
		{"a short string", "asc", `"asc"`},
		{"a long string", long, `"` + strings.Repeat("é", refusedValueRunes) + `…"`},
		{"a number", 35, "35"},
		{"a long JSON number", json.Number(strings.Repeat("9", 1000)), strings.Repeat("9", refusedValueRunes) + "…"},
		{"a boolean", true, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := refusedValueText(tc.value); got != tc.want {
				t.Errorf("refusedValueText() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGuardUnservableEnums_LargeValue_IsNamedByItsKindNotEchoed verifies the
// guard's refusal of an object or a list sent where an integer of a set
// belongs, at the top or inside a list, names the parameter and the kind of
// what was sent and repeats none of its content, however large: the dynamic
// and meta surfaces check no schema type, so such a value reaches the guard
// as it was sent, and its refusal goes back to the model and into the log.
func TestGuardUnservableEnums_LargeValue_IsNamedByItsKindNotEchoed(t *testing.T) {
	var calls atomic.Int64
	spec := NewActionSpec("guarded", enumGuardRoute(&calls), ActionSpecOptions{})
	padding := strings.Repeat("x", 4<<20)
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"an object for a required level", map[string]any{"required_level": map[string]any{"padding": padding}}, "required_level is an object, which"},
		{"a list for an optional level", map[string]any{"required_level": 10, "level": []any{padding}}, "level is a list, which"},
		{"an object for a rule's level", map[string]any{"required_level": 10, "rules": []any{map[string]any{"level": map[string]any{"padding": padding}}}}, "rules[0].level is an object, which"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			_, err := spec.Route.Handler(context.Background(), tc.params)
			if err == nil {
				t.Fatalf("Handler() error = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Handler() error = %.200q, want it to carry %q", err, tc.want)
			}
			if size := utf8.RuneCountInString(err.Error()); size > 512 {
				t.Errorf("Handler() error is %d runes long, want the sent value left out of it", size)
			}
			if calls.Load() != 0 {
				t.Errorf("handler ran %d times before the refusal, want none", calls.Load())
			}
		})
	}
}

// TestUnservableEnumRefusal_AnswersAsTheHandlerGuardDoes verifies the check a
// dispatcher makes before a safe-mode preview or a confirmation refuses what
// the handler's guard refuses, in the same words after the call's name, on a
// route whose handler no longer carries the guard, as a safe-mode preview's
// does not, and passes a value in the set, a route with no such enum and a
// route with no schema.
func TestUnservableEnumRefusal_AnswersAsTheHandlerGuardDoes(t *testing.T) {
	var calls atomic.Int64
	guarded := NewActionSpec("guarded", enumGuardRoute(&calls), ActionSpecOptions{}).Route
	previewed := guarded.WithBoundHandler(nil, func(*gitlabclient.Client) ActionFunc { return SafeModeActionFunc("guarded", guarded.InputType) })
	outside := map[string]any{"required_level": 15, "confirm": true}

	_, handlerErr := guarded.Handler(context.Background(), outside)
	if _, validation := errors.AsType[*ParamValidationError](handlerErr); !validation {
		t.Fatalf("the guarded handler error = %v, want a ParamValidationError", handlerErr)
	}
	refused := UnservableEnumRefusal("gitlab_demo/guarded", previewed, outside)
	if refused == nil || !refused.IsError {
		t.Fatalf("UnservableEnumRefusal(outside) = %+v, want a tool error", refused)
	}
	if text, want := textOf(t, refused), "gitlab_demo/guarded: "+handlerErr.Error(); text != want {
		t.Errorf("UnservableEnumRefusal(outside) = %q, want %q", text, want)
	}
	if refused = UnservableEnumRefusal("gitlab_demo/guarded", previewed, map[string]any{"required_level": 20}); refused != nil {
		t.Errorf("UnservableEnumRefusal(in the set) = %q, want nil", textOf(t, refused))
	}
	plain := RouteFunc(func(_ context.Context, input enumGuardRule) (enumGuardRule, error) { return input, nil })
	if refused = UnservableEnumRefusal("gitlab_demo/plain", plain, map[string]any{"level": 99}); refused != nil {
		t.Errorf("UnservableEnumRefusal(no unservable enum) = %q, want nil", textOf(t, refused))
	}
	if refused = UnservableEnumRefusal("gitlab_demo/bare", ActionRoute{}, outside); refused != nil {
		t.Errorf("UnservableEnumRefusal(no schema) = %q, want nil", textOf(t, refused))
	}
	if calls.Load() != 0 {
		t.Errorf("the guarded handler ran %d times, want none", calls.Load())
	}
}

// TestMakeMetaHandler_UnservableEnum_RefusedBeforePreviewAndConfirmation
// verifies the meta dispatcher refuses a value outside an enum no served
// schema carries before it answers with the safe-mode preview the route was
// rebound to, which runs no guard, and before it asks to confirm a
// destructive call, and still previews and asks for confirmation of a call
// whose value is in the set.
func TestMakeMetaHandler_UnservableEnum_RefusedBeforePreviewAndConfirmation(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	var calls atomic.Int64
	guarded := NewActionSpec("guarded", enumGuardRoute(&calls), ActionSpecOptions{}).Route
	previewed := guarded.WithBoundHandler(nil, func(*gitlabclient.Client) ActionFunc { return SafeModeActionFunc("demo.previewed", guarded.InputType) })
	destructive := guarded
	destructive.Destructive = true
	handler := MakeMetaHandler("gitlab_demo", ActionMap{"previewed": previewed, "destructive": destructive}, nil)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "gitlab_demo"}}
	const refusal = "required_level is 15, which is not one of the values it takes. Send one of 10, 20"
	for _, tc := range []struct {
		name    string
		action  string
		level   int
		want    string
		wantErr bool
	}{
		{"a preview of a value outside the set", "previewed", 15, "gitlab_demo/previewed: invalid params for this action: " + refusal, true},
		{"a preview of a value in the set", "previewed", 20, "demo.previewed", false},
		{"a confirmation of a value outside the set", "destructive", 15, "gitlab_demo/destructive: invalid params for this action: " + refusal, true},
		{"a confirmation of a value in the set", "destructive", 20, "may be irreversible", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, _, err := handler(context.Background(), req, MetaToolInput{Action: tc.action, Params: map[string]any{"required_level": tc.level}})
			if err != nil {
				t.Fatalf("handler() error = %v", err)
			}
			if text := textOf(t, result); !strings.Contains(text, tc.want) {
				t.Errorf("handler() text = %q, want it to carry %q", text, tc.want)
			}
			if tc.wantErr && !result.IsError {
				t.Errorf("handler() IsError = false, want the refusal as a tool error")
			}
			if calls.Load() != 0 {
				t.Errorf("the guarded handler ran %d times, want none", calls.Load())
			}
		})
	}
}

// TestEnumGuard_EdgeInputs_AreJudgedAsDocumented verifies the guard's parts
// on the inputs no catalog route sends them: an array named as a list, a
// value where an object's rule expects an object, a null element of a list
// whose items carry no values of their own, a null left out of the values a
// refusal names, and a route with no schema, which is left unguarded.
func TestEnumGuard_EdgeInputs_AreJudgedAsDocumented(t *testing.T) {
	t.Run("an array is a list", func(t *testing.T) {
		if got := refusedValueText([2]int{1, 2}); got != "a list" {
			t.Errorf("refusedValueText([2]int) = %q, want %q", got, "a list")
		}
	})
	objectRule := &enumRule{properties: map[string]*enumRule{"level": {values: []any{10, 20}}}}
	t.Run("not an object where the rule reads one", func(t *testing.T) {
		if err := objectRule.refuse("rule", "text"); err != nil {
			t.Errorf("refuse(text) = %v, want nil", err)
		}
	})
	t.Run("a null element of a list of objects", func(t *testing.T) {
		if err := objectRule.refuseItem("rules[0]", nil); err != nil {
			t.Errorf("refuseItem(nil) = %v, want nil", err)
		}
	})
	t.Run("null leaves the values named", func(t *testing.T) {
		if got := withoutNull([]any{nil, 10}); len(got) != 1 || got[0] != 10 {
			t.Errorf("withoutNull([nil 10]) = %v, want [10]", got)
		}
	})
	t.Run("a route with no schema", func(t *testing.T) {
		route := ActionRoute{Handler: func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil }}
		if got := guardUnservableEnums(route); got.enumGuarded {
			t.Error("guardUnservableEnums(no schema) guarded the route, want it left as it was")
		}
	})
}
