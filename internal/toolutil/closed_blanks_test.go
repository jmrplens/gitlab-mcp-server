// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"reflect"
	"testing"
)

// closedBlanksLink is the object of a list closedBlanksInput takes.
type closedBlanksLink struct {
	Kind string `json:"kind,omitempty"`
}

// closedBlanksLevel is a string type of its own, as client-go declares some.
type closedBlanksLevel string

// closedBlanksInput holds one parameter of each way a blank is read. Its Self
// field makes the type contain itself, as a type a schema is cut from can.
type closedBlanksInput struct {
	Must    string              `json:"must"`
	Sort    string              `json:"sort,omitempty"`
	Level   closedBlanksLevel   `json:"level,omitempty"`
	State   *string             `json:"state,omitempty"`
	Remove  Nullable[string]    `json:"remove,omitzero"`
	Free    string              `json:"free,omitempty"`
	Scope   []string            `json:"scope,omitempty"`
	Links   *[]closedBlanksLink `json:"links,omitempty"`
	Options struct {
		Mode string `json:"mode,omitempty"`
	} `json:"options,omitzero"`
	Count int64                        `json:"count,omitempty"`
	Reset Nullable[[]closedBlanksLink] `json:"reset,omitzero"`
	Self  *closedBlanksInput           `json:"self,omitempty"`
}

// closedBlanksFixture reads the blanks of closedBlanksInput from a schema
// that closes every parameter of it but free and count. The list of reset is
// decoded by a type that reads its own JSON, so what an element's blank means
// there is that type's to say.
func closedBlanksFixture() ClosedBlanks {
	closed := func() map[string]any { return map[string]any{"enum": []any{"a", "b"}} }
	object := func(name string) map[string]any {
		return map[string]any{"properties": map[string]any{name: closed()}}
	}
	return ClosedBlanksOf(ActionRoute{
		InputType: reflect.TypeFor[closedBlanksInput](),
		InputSchema: map[string]any{
			"required": []any{"must"},
			"properties": map[string]any{
				"must": closed(), "sort": closed(), "level": closed(), "state": closed(), "remove": closed(),
				"free":    map[string]any{"type": "string"},
				"scope":   map[string]any{"items": closed()},
				"links":   map[string]any{"items": object("kind")},
				"reset":   map[string]any{"items": object("kind")},
				"options": object("mode"),
				"count":   map[string]any{"enum": []any{1, 2}},
			},
		},
	})
}

// TestClosedBlanks_LeaveOut_DropsWhatDecodesToAnAbsence verifies, over the
// params of a meta call and the arguments of an individual one, that a blank
// is dropped where the handler reads it as the parameter left out and kept
// everywhere else, and that what the caller holds is not written to.
func TestClosedBlanks_LeaveOut_DropsWhatDecodesToAnAbsence(t *testing.T) {
	cases := []struct{ name, given, want string }{
		{"an empty string for a string", `{"must":"a","sort":""}`, `{"must":"a"}`},
		{"a null for a string", `{"sort":null}`, `{"sort":null}`},
		{"a null for a pointer", `{"state":null}`, `{}`},
		{"an empty string for a pointer, which is sent", `{"state":""}`, `{"state":""}`},
		{"a null that asks for a removal", `{"remove":null}`, `{"remove":null}`},
		{"a required parameter", `{"must":""}`, `{"must":""}`},
		{"an open parameter", `{"free":""}`, `{"free":""}`},
		{"a parameter closed to integers", `{"count":""}`, `{"count":""}`},
		{"a parameter of a named string type", `{"level":""}`, `{}`},
		{"a list where one value belongs", `{"sort":[""]}`, `{"sort":[""]}`},
		{"an element of a list", `{"scope":["a",""]}`, `{"scope":["a",""]}`},
		{"two blanks in one object", `{"must":"a","sort":"","level":""}`, `{"must":"a"}`},
		{"a field of an object", `{"options":{"mode":"","x":1}}`, `{"options":{"x":1}}`},
		{"a field of an object in a list", `{"links":[{"kind":"a"},{"kind":""},{"kind":""}]}`, `{"links":[{"kind":"a"},{},{}]}`},
		{"a list its own type decodes", `{"reset":[{"kind":""}]}`, `{"reset":[{"kind":""}]}`},
		{"nothing blank below", `{"links":[{"kind":"a"}],"options":{"mode":"b"},"free":""}`, `{"links":[{"kind":"a"}],"options":{"mode":"b"},"free":""}`},
		{"an unknown key, a large number and markup", `{"sort":"","other":"","id":12345678901234567890,"free":"<b>"}`, `{"free":"<b>","id":12345678901234567890,"other":""}`},
	}
	blanks := closedBlanksFixture()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(blanks.LeaveOutOf(json.RawMessage(tc.given))); got != tc.want {
				t.Errorf("LeaveOutOf(%s) = %s, want %s", tc.given, got, tc.want)
			}
			given := closedBlanksParams(t, tc.given)
			if got, want := blanks.LeaveOut(given), closedBlanksParams(t, tc.want); !reflect.DeepEqual(got, want) {
				t.Errorf("LeaveOut(%s) = %v, want %v", tc.given, got, want)
			}
			if !reflect.DeepEqual(given, closedBlanksParams(t, tc.given)) {
				t.Errorf("LeaveOut(%s) left the caller %v", tc.given, given)
			}
		})
	}
}

// closedBlanksParams decodes a JSON object as the params of a call.
func closedBlanksParams(t *testing.T, text string) map[string]any {
	t.Helper()
	var params map[string]any
	if err := json.Unmarshal([]byte(text), &params); err != nil {
		t.Fatal(err)
	}
	return params
}

// TestClosedBlanks_NothingToRead_LeavesTheCallAsItIs verifies that an action
// that closes nothing, and arguments that are no object, are passed on as
// they came, for whoever reads them next to judge.
func TestClosedBlanks_NothingToRead_LeavesTheCallAsItIs(t *testing.T) {
	cases := []struct {
		name   string
		blanks ClosedBlanks
		given  string
	}{
		{"no closed parameter", ClosedBlanksOf(ActionRoute{InputType: reflect.TypeFor[closedBlanksInput]()}), `{"sort":""}`},
		{"no input type", ClosedBlanksOf(ActionRoute{InputSchema: map[string]any{
			"items": map[string]any{}, "properties": map[string]any{"sort": map[string]any{"enum": []any{"a"}}},
		}}), `{"sort":""}`},
		{"arguments that are a string", closedBlanksFixture(), `"{\"sort\":\"\"}"`},
		{"an empty list", closedBlanksFixture(), `[""]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(tc.blanks.LeaveOutOf(json.RawMessage(tc.given))); got != tc.given {
				t.Errorf("LeaveOutOf(%s) = %s, want it untouched", tc.given, got)
			}
		})
	}
	if got := closedBlanksFixture().LeaveOut(nil); got != nil {
		t.Errorf("LeaveOut(nil) = %v, want nil", got)
	}
	params := map[string]any{"sort": ""}
	if got := (ClosedBlanks{}).LeaveOut(params); !reflect.DeepEqual(got, params) {
		t.Errorf("LeaveOut(%v) = %v for an action that closes nothing", params, got)
	}
}

// TestClosedBlanks_CallWithNoBlank_IsNotDecoded verifies that a call is read
// only when it can hold a blank: nearly every call holds none, its arguments
// may run to megabytes, and what decoding them would answer is already known.
// The same holds for any call of an action that closes nothing.
func TestClosedBlanks_CallWithNoBlank_IsNotDecoded(t *testing.T) {
	cases := []struct {
		name   string
		blanks ClosedBlanks
		given  json.RawMessage
	}{
		{"no blank in the call", closedBlanksFixture(), json.RawMessage(`{"must":"a","sort":"asc"}`)},
		{"nothing closed", ClosedBlanks{}, json.RawMessage(`{"must":"a","sort":""}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(100, func() { _ = tc.blanks.LeaveOutOf(tc.given) }); got != 0 {
				t.Errorf("LeaveOutOf(%s) allocates %.0f times, want the call passed on unread", tc.given, got)
			}
		})
	}
}
