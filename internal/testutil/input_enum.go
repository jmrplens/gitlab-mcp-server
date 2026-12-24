// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// AssertInputEnums holds the input schemas of a package's actions to the
// values each parameter publishes. schemas maps an action's name to its input
// schema, and want a parameter, written "action.field" or
// "action.object.field", to its values in the order the schema lists them,
// where object may be a list of objects. A list parameter is read through its
// items, which is where a client validates each element, and one whose enum
// sits on the list itself fails, since no array satisfies it, whether the list
// is the parameter or an object list on the way to it. nil means the parameter
// is there and publishes none.
//
// It takes schemas rather than specs because toolutil's own tests import this
// package.
func AssertInputEnums(t *testing.T, schemas map[string]map[string]any, want map[string][]string) {
	t.Helper()
	for key, values := range want {
		t.Run(key, func(t *testing.T) {
			reportInputEnum(t, schemas, key, values)
		})
	}
}

// inputEnumReporter is the part of [testing.T] the assertion fails through,
// an interface so its failures can be reported to a recorder.
type inputEnumReporter interface {
	Helper()
	Error(args ...any)
}

// reportInputEnum fails when the parameter key names is missing or publishes
// other values than want, and when a list key passes through publishes an enum
// of its own.
func reportInputEnum(t inputEnumReporter, schemas map[string]map[string]any, key string, want []string) {
	t.Helper()
	path := strings.Split(key, ".")
	node, ok := schemas[path[0]]
	if !ok {
		t.Error("no action is named " + path[0])
		return
	}
	for depth, name := range path[1:] {
		props, _ := node["properties"].(map[string]any)
		if node, ok = props[name].(map[string]any); !ok {
			t.Error("the input schema has no parameter at " + key)
			return
		}
		if items, isList := node["items"].(map[string]any); isList {
			if _, onList := node["enum"]; onList {
				t.Error(strings.Join(path[:depth+2], ".") + " publishes its enum on the list, which no array satisfies, instead of on its items")
			}
			node = items
		}
	}
	var got []string
	if enum, published := node["enum"]; published {
		// A schema holds the list as []any where it was decoded and as the type
		// of the Go list it was written from elsewhere, []string among them.
		members := reflect.ValueOf(enum)
		if members.Kind() != reflect.Slice {
			t.Error(fmt.Sprintf("%s publishes an enum of type %T, which is no list", key, enum))
			return
		}
		for i := range members.Len() {
			got = append(got, fmt.Sprint(members.Index(i).Interface()))
		}
	}
	if !slices.Equal(got, want) {
		t.Error(fmt.Sprintf("%s publishes %q, want %q", key, got, want))
	}
}
