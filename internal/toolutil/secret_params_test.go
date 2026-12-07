// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// secretCredentials is a nested object whose secret is one level down.
type secretCredentials struct {
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key" secret:"true"`
}

// secretVariable is one element of a list whose value is secret.
type secretVariable struct {
	Key   string `json:"key"`
	Value string `json:"value" secret:"true"`
}

// secretEmbedded is promoted into secretParamsInput, as encoding/json does.
type secretEmbedded struct {
	SigningToken string `json:"signing_token,omitempty" secret:"true"`
}

// secretParamsInput holds a secret at every depth the walk reaches: top
// level, promoted embed, pointer to a struct, slice of structs, map of
// structs, and a struct tagged whole.
type secretParamsInput struct {
	secretEmbedded
	Name        string                    `json:"name"`
	Token       string                    `json:"token,omitempty" secret:"true"`
	CVC         int                       `json:"cvc,omitempty" secret:"true"`
	Credentials *secretCredentials        `json:"credentials,omitempty"`
	Variables   []secretVariable          `json:"variables,omitempty"`
	Headers     map[string]secretVariable `json:"headers,omitempty"`
	Whole       *secretCredentials        `json:"whole,omitempty" secret:"true"`
}

// secretRecursive refers to itself, which the walk must not follow forever.
type secretRecursive struct {
	Password string           `json:"password" secret:"true"`
	Child    *secretRecursive `json:"child,omitempty"`
}

// TestRedactSecretParams_RedactsEveryDeclaredSecret verifies that each field
// tagged secret is replaced by the placeholder wherever the input type puts
// it, that what is not tagged survives as sent, and that a secret left empty
// stays empty so the preview still shows what the call would have left unset.
func TestRedactSecretParams_RedactsEveryDeclaredSecret(t *testing.T) {
	rt := reflect.TypeFor[secretParamsInput]()
	tests := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "top level and promoted embed",
			params: map[string]any{"name": "hook", "token": "t0ps3cret", "signing_token": "s1gn"},
			want:   map[string]any{"name": "hook", "token": RedactedSecretValue, "signing_token": RedactedSecretValue},
		},
		{
			name:   "number",
			params: map[string]any{"cvc": json.Number("123")},
			want:   map[string]any{"cvc": RedactedSecretValue},
		},
		{
			name:   "nested object",
			params: map[string]any{"credentials": map[string]any{"access_key_id": "AKIA", "secret_access_key": "wJalr"}},
			want:   map[string]any{"credentials": map[string]any{"access_key_id": "AKIA", "secret_access_key": RedactedSecretValue}},
		},
		{
			name:   "slice of objects",
			params: map[string]any{"variables": []any{map[string]any{"key": "A", "value": "1"}, map[string]any{"key": "B", "value": ""}}},
			want:   map[string]any{"variables": []any{map[string]any{"key": "A", "value": RedactedSecretValue}, map[string]any{"key": "B", "value": ""}}},
		},
		{
			name:   "map of objects",
			params: map[string]any{"headers": map[string]any{"X-Auth": map[string]any{"key": "X-Auth", "value": "bearer"}}},
			want:   map[string]any{"headers": map[string]any{"X-Auth": map[string]any{"key": "X-Auth", "value": RedactedSecretValue}}},
		},
		{
			name:   "struct tagged whole",
			params: map[string]any{"whole": map[string]any{"access_key_id": "AKIA"}},
			want:   map[string]any{"whole": RedactedSecretValue},
		},
		{
			name:   "empty values stay",
			params: map[string]any{"token": "", "signing_token": nil, "whole": map[string]any{}, "variables": []any{}},
			want:   map[string]any{"token": "", "signing_token": nil, "whole": map[string]any{}, "variables": []any{}},
		},
		{
			name:   "client spelling under case folding",
			params: map[string]any{"Token": "t0ps3cret", "CREDENTIALS": map[string]any{"Secret_Access_Key": "wJalr"}},
			want:   map[string]any{"Token": RedactedSecretValue, "CREDENTIALS": map[string]any{"Secret_Access_Key": RedactedSecretValue}},
		},
		{
			name:   "nested object sent as a string",
			params: map[string]any{"credentials": `{"secret_access_key":"wJalr"}`, "variables": "[]"},
			want:   map[string]any{"credentials": RedactedSecretValue, "variables": RedactedSecretValue},
		},
		{
			name:   "nested object sent empty",
			params: map[string]any{"credentials": "", "variables": nil},
			want:   map[string]any{"credentials": "", "variables": nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, err := json.Marshal(tt.params)
			if err != nil {
				t.Fatalf("marshal params: %v", err)
			}
			got := RedactSecretParams(rt, tt.params)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RedactSecretParams() = %#v, want %#v", got, tt.want)
			}
			after, err := json.Marshal(tt.params)
			if err != nil {
				t.Fatalf("marshal params: %v", err)
			}
			if string(before) != string(after) {
				t.Errorf("RedactSecretParams changed its argument: %s became %s", before, after)
			}
		})
	}
}

// TestRedactSecretParams_NothingToRedact_ReturnsTheSameMap verifies the
// common call, one without a credential, costs no copy: a nil type, a type
// declaring no secret, empty params and params carrying none of the declared
// secrets all hand back the map they were given.
func TestRedactSecretParams_NothingToRedact_ReturnsTheSameMap(t *testing.T) {
	type plain struct {
		Name string `json:"name"`
	}
	params := map[string]any{"name": "x"}
	tests := []struct {
		name string
		rt   reflect.Type
	}{
		{name: "nil type", rt: nil},
		{name: "type without secrets", rt: reflect.TypeFor[plain]()},
		{name: "secret absent", rt: reflect.TypeFor[secretParamsInput]()},
		{name: "pointer type", rt: reflect.TypeFor[*secretParamsInput]()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactSecretParams(tt.rt, params); reflect.ValueOf(got).Pointer() != reflect.ValueOf(params).Pointer() {
				t.Errorf("RedactSecretParams() returned a copy %v, want the same map", got)
			}
		})
	}
	if got := RedactSecretParams(reflect.TypeFor[secretParamsInput](), nil); got != nil {
		t.Errorf("RedactSecretParams(nil) = %v, want nil", got)
	}
}

// TestRedactSecretParams_RecursiveType_Terminates verifies a type that refers
// to itself is walked once and still redacted at every depth a value reaches:
// the child's node is the node of the type the walk already holds. A
// recursive type that holds no secret gets no tree at all, so a value of it
// is never mistaken for one that does.
func TestRedactSecretParams_RecursiveType_Terminates(t *testing.T) {
	params := map[string]any{"password": "p", "child": map[string]any{"password": "q", "child": map[string]any{"password": "r"}}}
	got := RedactSecretParams(reflect.TypeFor[secretRecursive](), params)
	want := map[string]any{"password": RedactedSecretValue, "child": map[string]any{"password": RedactedSecretValue, "child": map[string]any{"password": RedactedSecretValue}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RedactSecretParams() = %#v, want %#v", got, want)
	}

	type plainRecursive struct {
		Child *plainRecursive `json:"child,omitempty"`
		Name  string          `json:"name"`
	}
	if tree := secretTree(reflect.TypeFor[plainRecursive]()); tree != nil {
		t.Errorf("secretTree(plainRecursive) = %#v, want nil", tree)
	}
}

// TestRedactSecretArguments_RawJSON verifies the raw-arguments form the
// individual surface echoes: arguments carrying a declared secret are
// re-encoded with it redacted, and every other input comes back byte for
// byte, so a client's own spelling of a call without a credential survives.
func TestRedactSecretArguments_RawJSON(t *testing.T) {
	rt := reflect.TypeFor[secretParamsInput]()
	tests := []struct {
		name string
		rt   reflect.Type
		in   string
		want string
	}{
		{name: "secret redacted, number kept exact", rt: rt, in: `{"token":"t0ps3cret","name":"a","id":12345678901234567890}`, want: `{"id":12345678901234567890,"name":"a","token":"REDACTED"}`},
		{name: "nested secret", rt: rt, in: `{"variables":[{"key":"A","value":"1"}]}`, want: `{"variables":[{"key":"A","value":"REDACTED"}]}`},
		{name: "no secret keeps the bytes", rt: rt, in: "{ \"name\" : \"a\" }", want: "{ \"name\" : \"a\" }"},
		{name: "empty secret keeps the bytes", rt: rt, in: `{"token":""}`, want: `{"token":""}`},
		{name: "not an object", rt: rt, in: `["token"]`, want: `["token"]`},
		{name: "null", rt: rt, in: `null`, want: `null`},
		{name: "invalid", rt: rt, in: `{`, want: `{`},
		{name: "no type", rt: nil, in: `{"token":"t0ps3cret"}`, want: `{"token":"t0ps3cret"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(RedactSecretArguments(tt.rt, json.RawMessage(tt.in))); got != tt.want {
				t.Errorf("RedactSecretArguments(%s) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

// TestInputSchemaForType_NestedSecrets_AreWriteOnly verifies the served input
// schema marks writeOnly on a secret at every depth jsonschema-go inlines:
// under properties, under items and under additionalProperties, and on a
// struct tagged whole, and nowhere else.
func TestInputSchemaForType_NestedSecrets_AreWriteOnly(t *testing.T) {
	schema := inputSchemaForType(reflect.TypeFor[secretParamsInput]())
	if schema == nil {
		t.Fatal("inputSchemaForType() = nil")
	}
	prop := func(node map[string]any, path ...string) map[string]any {
		t.Helper()
		for _, key := range path {
			next, ok := node[key].(map[string]any)
			if !ok {
				t.Fatalf("schema has no object at %v: %v", path, node)
			}
			node = next
		}
		return node
	}
	tests := []struct {
		name      string
		path      []string
		writeOnly bool
	}{
		{name: "token", path: []string{"properties", "token"}, writeOnly: true},
		{name: "signing_token", path: []string{"properties", "signing_token"}, writeOnly: true},
		{name: "cvc", path: []string{"properties", "cvc"}, writeOnly: true},
		{name: "credentials.secret_access_key", path: []string{"properties", "credentials", "properties", "secret_access_key"}, writeOnly: true},
		{name: "variables[].value", path: []string{"properties", "variables", "items", "properties", "value"}, writeOnly: true},
		{name: "headers{}.value", path: []string{"properties", "headers", "additionalProperties", "properties", "value"}, writeOnly: true},
		{name: "whole", path: []string{"properties", "whole"}, writeOnly: true},
		{name: "name", path: []string{"properties", "name"}},
		{name: "credentials", path: []string{"properties", "credentials"}},
		{name: "credentials.access_key_id", path: []string{"properties", "credentials", "properties", "access_key_id"}},
		{name: "variables[].key", path: []string{"properties", "variables", "items", "properties", "key"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, marked := prop(schema, tt.path...)["writeOnly"]
			if tt.writeOnly && got != true {
				t.Errorf("writeOnly = %v, want true", got)
			}
			if !tt.writeOnly && marked {
				t.Errorf("writeOnly = %v, want absent", got)
			}
		})
	}
}

// TestSafeModeActionFunc_RedactsTheInputTypesSecrets verifies the dispatcher
// surfaces' preview redacts what the action's input type declares secret, and
// still echoes everything else, so the preview reads as the call it blocked
// without handing the credential back (issue 2000).
func TestSafeModeActionFunc_RedactsTheInputTypesSecrets(t *testing.T) {
	action := SafeModeActionFunc("ci_variable.create", reflect.TypeFor[secretParamsInput]())
	result, err := action(context.Background(), map[string]any{
		"name":        "deploy",
		"token":       "glpat-0123456789",
		"credentials": map[string]any{"access_key_id": "AKIA", "secret_access_key": "wJalr"},
	})
	if err != nil {
		t.Fatalf("preview error = %v", err)
	}
	preview, ok := result.(SafeModePreview)
	if !ok {
		t.Fatalf("result = %T, want SafeModePreview", result)
	}
	want := `{"credentials":{"access_key_id":"AKIA","secret_access_key":"REDACTED"},"name":"deploy","token":"REDACTED"}`
	if string(preview.Params) != want {
		t.Errorf("preview params = %s, want %s", preview.Params, want)
	}
	card := FormatSafeModePreviewMarkdown(preview)
	for _, secret := range []string{"glpat-0123456789", "wJalr"} {
		t.Run(secret, func(t *testing.T) {
			if strings.Contains(card, secret) {
				t.Errorf("preview card carries the secret %q:\n%s", secret, card)
			}
		})
	}
}
