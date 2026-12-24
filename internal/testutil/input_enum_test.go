// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"fmt"
	"strings"
	"testing"
)

// enumSchemas is one action with a string, a list, a nested object, a list of
// objects, a free string, a list whose enum sits where no array satisfies it,
// a string and a list whose enum is a []string, an enum that is no list, and
// a list of objects with an enum on the list as well as on a field.
func enumSchemas() map[string]map[string]any {
	enum := func(values ...any) map[string]any { return map[string]any{"type": "string", "enum": values} }
	return map[string]map[string]any{"create": {"properties": map[string]any{
		"status": enum("open", "closed"),
		"scopes": map[string]any{"type": "array", "items": enum("api")},
		"rule":   map[string]any{"type": "object", "properties": map[string]any{"access": enum("group")}},
		"links":  map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"level": enum(0, 30)}}},
		"name":   map[string]any{"type": "string"},
		"wrong":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "enum": []any{"api"}},
		"kind":   map[string]any{"type": "string", "enum": []string{"alpha", "beta"}},
		"kinds":  map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"alpha"}}},
		"broken": map[string]any{"type": "string", "enum": "alpha"},
		"rules": map[string]any{"type": "array", "enum": []any{"custom"}, "items": map[string]any{
			"type": "object", "properties": map[string]any{"type": enum("custom")},
		}},
	}}}
}

// TestAssertInputEnums_ReadsEachParameterWhereItsEnumLives verifies the values
// are read from a string, from the items of a list, from a nested object and
// from the objects of a list, whichever Go list holds them, and that nil
// states a parameter that publishes none.
func TestAssertInputEnums_ReadsEachParameterWhereItsEnumLives(t *testing.T) {
	AssertInputEnums(t, enumSchemas(), map[string][]string{
		"create.status":      {"open", "closed"},
		"create.scopes":      {"api"},
		"create.rule.access": {"group"},
		"create.links.level": {"0", "30"},
		"create.name":        nil,
		"create.kind":        {"alpha", "beta"},
		"create.kinds":       {"alpha"},
	})
}

// enumErrors records what the assertion reports.
type enumErrors struct{ messages []string }

func (e *enumErrors) Helper() {}

func (e *enumErrors) Error(args ...any) { e.messages = append(e.messages, fmt.Sprint(args...)) }

// TestAssertInputEnums_ReportsWhatDiffers verifies each way a schema can fail
// the assertion is reported, a parameter that is not there among them, so a
// renamed action cannot pass for one that publishes nothing.
func TestAssertInputEnums_ReportsWhatDiffers(t *testing.T) {
	cases := map[string]struct {
		key    string
		values []string
		want   string
	}{
		"unknown action":        {key: "update.status", want: "no action is named update"},
		"unknown parameter":     {key: "create.state", want: "no parameter at create.state"},
		"other values":          {key: "create.status", values: []string{"open"}, want: `publishes ["open" "closed"], want ["open"]`},
		"enum on the list":      {key: "create.wrong", want: "create.wrong publishes its enum on the list"},
		"enum on a list above":  {key: "create.rules.type", values: []string{"custom"}, want: "create.rules publishes its enum on the list"},
		"a []string wanted nil": {key: "create.kind", want: `publishes ["alpha" "beta"], want []`},
		"an enum that is none":  {key: "create.broken", want: "publishes an enum of type string, which is no list"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := &enumErrors{}
			reportInputEnum(recorder, enumSchemas(), tc.key, tc.values)
			if len(recorder.messages) != 1 || !strings.Contains(recorder.messages[0], tc.want) {
				t.Errorf("reported %q, want one message containing %q", recorder.messages, tc.want)
			}
		})
	}
}
