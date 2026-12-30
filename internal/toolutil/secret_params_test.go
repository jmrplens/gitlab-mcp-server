// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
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
			name:   "nested object sent as an array",
			params: map[string]any{"credentials": []any{"wJalr"}},
			want:   map[string]any{"credentials": RedactedSecretValue},
		},
		{
			name:   "nested object sent empty",
			params: map[string]any{"credentials": "", "variables": nil},
			want:   map[string]any{"credentials": "", "variables": nil},
		},
		{
			name:   "empty arrays stay as sent",
			params: map[string]any{"whole": []any{}, "credentials": []any{}},
			want:   map[string]any{"whole": []any{}, "credentials": []any{}},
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
	tree := secretTree(reflect.TypeFor[plainRecursive]())
	if tree == nil || tree.holds || tree.fields["child"] != tree {
		t.Fatalf("secretTree(plainRecursive) = %#v, want a node that holds no secret and points back at itself", tree)
	}
	plainParams := map[string]any{"name": "a", "child": "not an object"}
	if plainGot := RedactSecretParams(reflect.TypeFor[plainRecursive](), plainParams); !reflect.DeepEqual(plainGot, plainParams) {
		t.Errorf("RedactSecretParams(plainRecursive) = %#v, want %#v", plainGot, plainParams)
	}
}

// TestRedactSecretArguments_RawJSON verifies the raw-arguments form the
// individual surface echoes: arguments carrying a declared secret are
// re-encoded with it redacted, and an object without one comes back byte for
// byte, so a client's own spelling of a call without a credential survives.
// Arguments a raw handler receives unvalidated are held too: an object sent
// as a JSON string is redacted as that object, and an array, a scalar or
// bytes that do not parse are echoed as null rather than as sent.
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
		{name: "duplicate member re-encoded as decoded", rt: rt, in: `{"token":"glpat-REAL","name":"a","token":""}`, want: `{"name":"a","token":""}`},
		{name: "undeclared credential redacted", rt: rt, in: `{"name":"a","private_token":"glpat-REAL"}`, want: `{"name":"a","private_token":"REDACTED"}`},
		{name: "array echoed as null", rt: rt, in: `["glpat-REAL"]`, want: `null`},
		{name: "number echoed as null", rt: rt, in: `42`, want: `null`},
		{name: "null", rt: rt, in: `null`, want: `null`},
		{name: "null with spaces", rt: rt, in: " null ", want: " null "},
		{name: "absent", rt: rt, in: ``, want: ``},
		{name: "invalid echoed as null", rt: rt, in: `{"token":"glpat-REAL"`, want: `null`},
		{name: "string-wrapped object redacted as the object", rt: rt, in: `"{\"name\":\"a\",\"token\":\"glpat-REAL\"}"`, want: `{"name":"a","token":"REDACTED"}`},
		{name: "string-wrapped object without a secret keeps the bytes", rt: rt, in: `"{\"name\":\"a\"}"`, want: `"{\"name\":\"a\"}"`},
		{name: "string that holds no object echoed as null", rt: rt, in: `"glpat-REAL"`, want: `null`},
		{name: "no type", rt: nil, in: `{"token":"t0ps3cret"}`, want: `{"token":"t0ps3cret"}`},
		{name: "no type, not an object", rt: nil, in: `["t0ps3cret"]`, want: `["t0ps3cret"]`},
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

// secretModesEmbedded is promoted into secretModesInput through an embed
// tagged secret, which makes every member it promotes secret.
type secretModesEmbedded struct {
	Region      string `json:"region"`
	SecretValue string `json:"secret_value"`
}

// secretNamedPair is one element of a list of name and value pairs, whose
// value is secret when its name reads as a credential.
type secretNamedPair struct {
	Name  string `json:"name"`
	Value any    `json:"value,omitempty" secret:"by_name"`
}

// secretPlainNested is an object that holds no declared secret.
type secretPlainNested struct {
	Label string `json:"label"`
}

// secretModesInput carries one field in each mode the secret tag names, an
// embed tagged whole, a tag that turns the field off and one that names no
// mode.
type secretModesInput struct {
	secretModesEmbedded `secret:"true"`
	Variables           map[string]string `json:"variables,omitempty" secret:"values"`
	Tags                []string          `json:"tags,omitempty" secret:"values"`
	Single              string            `json:"single,omitempty" secret:"values"`
	Config              map[string]any    `json:"config,omitempty" secret:"names"`
	Remote              string            `json:"remote,omitempty" secret:"url"`
	Inputs              []secretNamedPair `json:"inputs,omitempty"`
	Off                 string            `json:"off,omitempty" secret:"false"`
	Mistyped            string            `json:"mistyped,omitempty" secret:"yes"`
}

// TestRedactSecretParams_EachTagMode verifies what each mode of the secret
// tag redacts: values the elements of a list and the values of an object with
// its keys kept, names the members of a free-form object named like a
// credential at any depth, url the user information and query values of a
// URL, and an embed tagged whole every member it promotes. A tag of false
// declares nothing, and one that names no mode redacts the whole value.
func TestRedactSecretParams_EachTagMode(t *testing.T) {
	rt := reflect.TypeFor[secretModesInput]()
	tests := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "values of an object, keys kept",
			params: map[string]any{"variables": map[string]any{"DEPLOY_ENV": "production", "EMPTY": ""}},
			want:   map[string]any{"variables": map[string]any{"DEPLOY_ENV": RedactedSecretValue, "EMPTY": ""}},
		},
		{
			name:   "values of a list",
			params: map[string]any{"tags": []any{"a", "b"}},
			want:   map[string]any{"tags": []any{RedactedSecretValue, RedactedSecretValue}},
		},
		{
			name:   "values on a scalar redacts it whole",
			params: map[string]any{"single": "s3cr3t"},
			want:   map[string]any{"single": RedactedSecretValue},
		},
		{
			name: "names at any depth",
			params: map[string]any{"config": map[string]any{
				"webhook":  "https://hooks.example.com/T000/B000/XXXX",
				"username": "bot",
				"password": "hunter2",
				"nested":   map[string]any{"api_key": "k", "enabled": true},
				"list":     []any{map[string]any{"token": "t"}, map[string]any{"name": "n"}},
				"password_authentication_enabled_for_web": true,
				"token": "",
			}},
			want: map[string]any{"config": map[string]any{
				"webhook":  RedactedSecretValue,
				"username": "bot",
				"password": RedactedSecretValue,
				"nested":   map[string]any{"api_key": RedactedSecretValue, "enabled": true},
				"list":     []any{map[string]any{"token": RedactedSecretValue}, map[string]any{"name": "n"}},
				"password_authentication_enabled_for_web": true,
				"token": "",
			}},
		},
		{
			name: "names reads integration and settings credentials",
			params: map[string]any{"config": map[string]any{
				"google_iap_service_account_json":                  `{"private_key":"-----BEGIN PRIVATE KEY-----"}`,
				"google_iap_audience_client_id":                    "client.apps.example.com",
				"diffblue_license_key":                             "LIC-1",
				"user_key":                                         "u4bc",
				"product_analytics_configurator_connection_string": "https://user:pass@configurator.example.com",
			}},
			want: map[string]any{"config": map[string]any{
				"google_iap_service_account_json":                  RedactedSecretValue,
				"google_iap_audience_client_id":                    "client.apps.example.com",
				"diffblue_license_key":                             RedactedSecretValue,
				"user_key":                                         RedactedSecretValue,
				"product_analytics_configurator_connection_string": RedactedSecretValue,
			}},
		},
		{
			name: "names reads a number under a credential's own name",
			params: map[string]any{"config": map[string]any{
				"password":                json.Number("12345678"),
				"pin":                     float64(1234),
				"vault_secret_id":         float64(7),
				"db_pass":                 json.Number("99"),
				"card_cvv":                float64(123),
				"minimum_password_length": json.Number("12"),
				"password_authentication_enabled_for_web": false,
			}},
			want: map[string]any{"config": map[string]any{
				"password":                RedactedSecretValue,
				"pin":                     RedactedSecretValue,
				"vault_secret_id":         RedactedSecretValue,
				"db_pass":                 RedactedSecretValue,
				"card_cvv":                RedactedSecretValue,
				"minimum_password_length": json.Number("12"),
				"password_authentication_enabled_for_web": false,
			}},
		},
		{
			name: "names reads the credentials of a URL",
			params: map[string]any{"config": map[string]any{
				"elasticsearch_url":  "https://elastic:hunter2@search.example.com:9200",
				"mirror_urls":        []any{"https://u:t@a.example.com/r.git", "https://b.example.com/r.git", float64(3), map[string]any{"token": "t"}},
				"callback_uri":       "https://example.com/cb?code=abc",
				"home_page_url":      "https://example.com",
				"api_url":            map[string]any{"password": "p"},
				"bad_url":            "://user:pass@",
				"unparsed_urls_list": "not a list",
				"remote_url":         "oauth2:glpat-opaque@gitlab.example.com/g/r.git",
				"redirect_uri":       "https://example.com/cb#access_token=glpat-fragment",
			}},
			want: map[string]any{"config": map[string]any{
				"remote_url":         RedactedSecretValue,
				"redirect_uri":       "https://example.com/cb#" + RedactedSecretValue,
				"elasticsearch_url":  "https://REDACTED@search.example.com:9200",
				"mirror_urls":        []any{"https://REDACTED@a.example.com/r.git", "https://b.example.com/r.git", float64(3), map[string]any{"token": RedactedSecretValue}},
				"callback_uri":       "https://example.com/cb?code=REDACTED",
				"home_page_url":      "https://example.com",
				"api_url":            map[string]any{"password": RedactedSecretValue},
				"bad_url":            RedactedSecretValue,
				"unparsed_urls_list": "not a list",
			}},
		},
		{
			name: "names reads a value that is a URL whatever its name",
			params: map[string]any{"config": map[string]any{
				"ci_telemetry_otel_endpoint": "https://u:p4ss@otel.example.com/x",
				"clone_root":                 "ssh://git:p4ss@git.example.com, https://b.example.com",
				"allowlist":                  []any{"https://u:p4ss@a.example.com", "*.example.com", "10.0.0.0/8"},
				"custom_values":              map[string]any{"item_template": "https://ext.example.com/item?sig=abc"},
				"collector_host":             "https://collector.example.com",
				"internal_regex":             `^https://u:p@.*\.example\.com$`,
				"help_page_text":             "Sign in at https://u:p@example.com first.",
				"notification_email":         "admin@example.com",
			}},
			want: map[string]any{"config": map[string]any{
				"ci_telemetry_otel_endpoint": "https://REDACTED@otel.example.com/x",
				"clone_root":                 "ssh://REDACTED@git.example.com, https://b.example.com",
				"allowlist":                  []any{"https://REDACTED@a.example.com", "*.example.com", "10.0.0.0/8"},
				"custom_values":              map[string]any{"item_template": "https://ext.example.com/item?sig=REDACTED"},
				"collector_host":             "https://collector.example.com",
				"internal_regex":             `^https://u:p@.*\.example\.com$`,
				"help_page_text":             "Sign in at https://u:p@example.com first.",
				"notification_email":         "admin@example.com",
			}},
		},
		{
			name: "by name redacts the value of a pair whose name is a credential's",
			params: map[string]any{"inputs": []any{
				map[string]any{"name": "deploy_token", "value": "glpat-1"},
				map[string]any{"name": "environment", "value": "staging"},
				map[string]any{"name": "api_password", "value": ""},
				map[string]any{"Name": "DB_PASSWORD", "value": float64(5)},
				map[string]any{"value": "no name"},
				map[string]any{"name": float64(1), "value": "name not text"},
			}},
			want: map[string]any{"inputs": []any{
				map[string]any{"name": "deploy_token", "value": RedactedSecretValue},
				map[string]any{"name": "environment", "value": "staging"},
				map[string]any{"name": "api_password", "value": ""},
				map[string]any{"Name": "DB_PASSWORD", "value": RedactedSecretValue},
				map[string]any{"value": "no name"},
				map[string]any{"name": float64(1), "value": "name not text"},
			}},
		},
		{
			name:   "names with no credential",
			params: map[string]any{"config": map[string]any{"channel": "#ops", "list": []any{"a"}}},
			want:   map[string]any{"config": map[string]any{"channel": "#ops", "list": []any{"a"}}},
		},
		{
			name:   "names on a value that is not an object",
			params: map[string]any{"config": `{"password":"hunter2"}`},
			want:   map[string]any{"config": RedactedSecretValue},
		},
		{
			name:   "url user information",
			params: map[string]any{"remote": "https://user:glpat-0123@example.com/group/repo.git"},
			want:   map[string]any{"remote": "https://REDACTED@example.com/group/repo.git"},
		},
		{
			name:   "url query values",
			params: map[string]any{"remote": "https://storage.example.com/bucket/export.tar.gz?X-Amz-Signature=abc&X-Amz-Expires=60"},
			want:   map[string]any{"remote": "https://storage.example.com/bucket/export.tar.gz?X-Amz-Expires=REDACTED&X-Amz-Signature=REDACTED"},
		},
		{
			name:   "url without credentials",
			params: map[string]any{"remote": "https://example.com/group/repo.git"},
			want:   map[string]any{"remote": "https://example.com/group/repo.git"},
		},
		{
			name:   "url that does not parse",
			params: map[string]any{"remote": "://user:pass@"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			// url.Parse reads oauth2 as the scheme and the rest, token
			// included, as the opaque part, with no user information.
			name:   "url read as opaque",
			params: map[string]any{"remote": "oauth2:glpat-opaque@gitlab.example.com/g/r.git"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url with no scheme whose user information lands in the path",
			params: map[string]any{"remote": "glpat-path@gitlab.example.com/g/r.git"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url with one slash whose user information lands in the path",
			params: map[string]any{"remote": "https:/user:glpat-slash@gitlab.example.com/g/r.git"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url fragment",
			params: map[string]any{"remote": "https://example.com/cb#access_token=glpat-fragment&state=s"},
			want:   map[string]any{"remote": "https://example.com/cb#" + RedactedSecretValue},
		},
		{
			name:   "url user information, query and fragment together",
			params: map[string]any{"remote": "https://u:glpat-user@example.com/r.git?sig=glpat-query#glpat-fragment"},
			want:   map[string]any{"remote": "https://REDACTED@example.com/r.git?sig=REDACTED#REDACTED"},
		},
		{
			name:   "url with no host and no credential",
			params: map[string]any{"remote": "/group/repo.git"},
			want:   map[string]any{"remote": "/group/repo.git"},
		},
		{
			name:   "url sent as something else",
			params: map[string]any{"remote": json.Number("42")},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "embed tagged whole",
			params: map[string]any{"region": "eu", "secret_value": "s"},
			want:   map[string]any{"region": RedactedSecretValue, "secret_value": RedactedSecretValue},
		},
		{
			name:   "false and an unknown mode",
			params: map[string]any{"off": "visible", "mistyped": "hidden"},
			want:   map[string]any{"off": "visible", "mistyped": RedactedSecretValue},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactSecretParams(rt, tt.params); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RedactSecretParams() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// secretDeepToken holds, one embed down, a token field whose type holds a
// secret rather than being one.
type secretDeepToken struct {
	Token secretCredentials `json:"token"`
}

// secretShallowWins declares the token after the embed that promotes a
// deeper one, which encoding/json's dominance rule hides.
type secretShallowWins struct {
	secretDeepToken
	Token string `json:"token" secret:"true"`
}

// secretHiddenName is promoted under a name its embedder declares itself.
type secretHiddenName struct {
	Name string `json:"name" secret:"true"`
}

// secretShallowHides declares an untagged name before the embed whose tagged
// name of the same spelling encoding/json never decodes into.
type secretShallowHides struct {
	Name string `json:"name"`
	secretHiddenName
}

// secretTwinA and secretTwinB promote the same name at the same depth when
// embedSideBySide embeds both, which is the case under test.
type (
	secretTwinA struct {
		Key string `json:"key" secret:"true"`
	}
	secretTwinB struct {
		Key string `json:"key"`
	}
)

// embedSideBySide builds, at run time, a struct that embeds first and second
// at the same depth. A struct declared that way in the source is the
// ambiguity the tests pin, and also what the structtag check of go vet
// reports as a repeated JSON tag, which the plain `go vet ./...` of CI does
// not let a nolint comment excuse.
func embedSideBySide(first, second reflect.Type) reflect.Type {
	return reflect.StructOf([]reflect.StructField{
		{Name: "First", Type: first, Anonymous: true},
		{Name: "Second", Type: second, Anonymous: true},
	})
}

// TestRedactSecretParams_URLListsAndNamedURLs verifies the URL readings the
// tag modes share: a by_name value under a name that says it is a URL has its
// credentials redacted though the name is not a credential's, a
// comma-separated list of URLs is redacted address by address, a comma with
// an @ after it that is not such a list is redacted whole, and a comma inside
// a query value leaves the URL read as one.
func TestRedactSecretParams_URLListsAndNamedURLs(t *testing.T) {
	rt := reflect.TypeFor[secretModesInput]()
	tests := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{
			name: "by name redacts the credentials of a URL whose name says it is one",
			params: map[string]any{"inputs": []any{
				map[string]any{"name": "remote_url", "value": "https://user:secret@example.com/repo.git"},
				map[string]any{"name": "home_page_url", "value": "https://example.com"},
				map[string]any{"name": "settings", "value": map[string]any{"token": "t", "region": "eu"}},
			}},
			want: map[string]any{"inputs": []any{
				map[string]any{"name": "remote_url", "value": "https://REDACTED@example.com/repo.git"},
				map[string]any{"name": "home_page_url", "value": "https://example.com"},
				map[string]any{"name": "settings", "value": map[string]any{"token": RedactedSecretValue, "region": "eu"}},
			}},
		},
		{
			name:   "url list redacts each address",
			params: map[string]any{"remote": "https://a.example.com/, https://user:secret@b.example.com/?k=v"},
			want:   map[string]any{"remote": "https://a.example.com/, https://REDACTED@b.example.com/?k=REDACTED"},
		},
		{
			name:   "url whose query value holds a comma and an address",
			params: map[string]any{"remote": "https://storage.example.com/archive?token=first,https://example.com/SECRET"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url whose fragment holds a comma and an address",
			params: map[string]any{"remote": "https://example.com/cb#t=a,https://example.com/SECRET"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url list with no credential",
			params: map[string]any{"remote": "https://a.example.com/,https://b.example.com/"},
			want:   map[string]any{"remote": "https://a.example.com/,https://b.example.com/"},
		},
		{
			name:   "url with a comma and an at sign after it that is not a list",
			params: map[string]any{"remote": "https://a.example.com/,user:secret@b.example.com/"},
			want:   map[string]any{"remote": RedactedSecretValue},
		},
		{
			name:   "url with a comma in a query value",
			params: map[string]any{"remote": "https://a.example.com/r?ids=1,2"},
			want:   map[string]any{"remote": "https://a.example.com/r?ids=REDACTED"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactSecretParams(rt, tt.params); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RedactSecretParams() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestRedactSecretParams_PromotedNames_FollowDominance verifies a JSON name
// is redacted as the field encoding/json decodes it into: the shallowest one,
// so a tagged field of the struct itself is redacted whole even when a deeper
// promoted field of the same name only holds a secret, an untagged field of
// the struct itself hides a tagged promoted one, and two embeds promoting a
// name at the same depth redact it if either is secret.
func TestRedactSecretParams_PromotedNames_FollowDominance(t *testing.T) {
	tests := []struct {
		name   string
		rt     reflect.Type
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "shallow tagged field wins",
			rt:     reflect.TypeFor[secretShallowWins](),
			params: map[string]any{"token": map[string]any{"access_key_id": "AKIA", "secret_access_key": "wJalr"}},
			want:   map[string]any{"token": RedactedSecretValue},
		},
		{
			name:   "shallow untagged field hides a deeper tagged one",
			rt:     reflect.TypeFor[secretShallowHides](),
			params: map[string]any{"name": "visible"},
			want:   map[string]any{"name": "visible"},
		},
		{
			name:   "two embeds at the same depth",
			rt:     embedSideBySide(reflect.TypeFor[secretTwinA](), reflect.TypeFor[secretTwinB]()),
			params: map[string]any{"key": "k"},
			want:   map[string]any{"key": RedactedSecretValue},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactSecretParams(tt.rt, tt.params); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RedactSecretParams() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestIsSecretField_ReadsEveryMode verifies a field is secret under every
// mode the tag names and under a value that names none, and is not under an
// absent tag or false.
func TestIsSecretField_ReadsEveryMode(t *testing.T) {
	rt := reflect.TypeFor[secretModesInput]()
	tests := []struct {
		field string
		want  bool
	}{
		{field: "secretModesEmbedded", want: true},
		{field: "Variables", want: true},
		{field: "Config", want: true},
		{field: "Remote", want: true},
		{field: "Mistyped", want: true},
		{field: "Inputs", want: false},
		{field: "Off", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			field, ok := rt.FieldByName(tt.field)
			if !ok {
				t.Fatalf("secretModesInput has no field %s", tt.field)
			}
			if got := IsSecretField(field); got != tt.want {
				t.Errorf("IsSecretField(%s) = %v, want %v", tt.field, got, tt.want)
			}
		})
	}
	plain, _ := reflect.TypeFor[secretCredentials]().FieldByName("AccessKeyID")
	if IsSecretField(plain) {
		t.Error("IsSecretField(AccessKeyID) = true, want false for an untagged field")
	}
	pairValue, _ := reflect.TypeFor[secretNamedPair]().FieldByName("Value")
	if !IsSecretField(pairValue) {
		t.Error("IsSecretField(secretNamedPair.Value) = false, want true for a field tagged by_name")
	}
}

// secretUndeclaredInput holds objects whose structs declare no secret: one
// directly, a list of them, and through two embeds that promote one JSON
// name at the same depth once embedSideBySide embeds them, one of which holds
// a secret and one of which does not.
type (
	secretTwinPlain struct {
		Inner secretPlainNested `json:"inner"`
	}
	secretTwinSecret struct {
		Inner secretCredentials `json:"inner"`
	}
	secretTwinPlainToo struct {
		Inner secretPlainNested `json:"inner"`
	}
	secretUndeclaredInput struct {
		Name  string              `json:"name"`
		Plain secretPlainNested   `json:"plain"`
		Items []secretPlainNested `json:"items,omitempty"`
		Count int                 `json:"count,omitempty"`
	}
)

// TestRedactSecretParams_UndeclaredMembers_ReadAsFreeForm verifies a member
// the input type does not declare is read as a free-form object's member at
// every depth a struct describes, in a type that declares no secret at all as
// in one that does: a client can send a credential under a name the struct
// never spells, which no handler decodes and the preview would otherwise
// echo. A declared member is redacted only as its field says, and a struct
// holding no secret sent in a shape it cannot decode from is left as sent.
func TestRedactSecretParams_UndeclaredMembers_ReadAsFreeForm(t *testing.T) {
	tests := []struct {
		name   string
		rt     reflect.Type
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "top level of a type without secrets",
			rt:     reflect.TypeFor[secretUndeclaredInput](),
			params: map[string]any{"name": "hook", "secret_token": "s3cr3t", "count": json.Number("3")},
			want:   map[string]any{"name": "hook", "secret_token": RedactedSecretValue, "count": json.Number("3")},
		},
		{
			name:   "nested struct and list of structs",
			rt:     reflect.TypeFor[secretUndeclaredInput](),
			params: map[string]any{"plain": map[string]any{"label": "a", "password": "p"}, "items": []any{map[string]any{"LABEL": "b", "extra": map[string]any{"api_key": "k"}}}},
			want:   map[string]any{"plain": map[string]any{"label": "a", "password": RedactedSecretValue}, "items": []any{map[string]any{"LABEL": "b", "extra": map[string]any{"api_key": RedactedSecretValue}}}},
		},
		{
			name:   "struct without secrets in another shape",
			rt:     reflect.TypeFor[secretUndeclaredInput](),
			params: map[string]any{"plain": "label", "items": "[]"},
			want:   map[string]any{"plain": "label", "items": "[]"},
		},
		{
			name:   "undeclared beside declared secrets",
			rt:     reflect.TypeFor[secretParamsInput](),
			params: map[string]any{"name": "hook", "private_token": "glpat-1", "credentials": map[string]any{"password": "p", "access_key_id": "AKIA"}},
			want:   map[string]any{"name": "hook", "private_token": RedactedSecretValue, "credentials": map[string]any{"password": RedactedSecretValue, "access_key_id": "AKIA"}},
		},
		{
			name:   "embeds sharing a name, one holding a secret",
			rt:     embedSideBySide(reflect.TypeFor[secretTwinPlain](), reflect.TypeFor[secretTwinSecret]()),
			params: map[string]any{"inner": map[string]any{"secret_access_key": "w", "label": "a"}},
			want:   map[string]any{"inner": map[string]any{"secret_access_key": RedactedSecretValue, "label": "a"}},
		},
		{
			name:   "embeds sharing a name, neither holding a secret",
			rt:     embedSideBySide(reflect.TypeFor[secretTwinPlain](), reflect.TypeFor[secretTwinPlainToo]()),
			params: map[string]any{"inner": map[string]any{"label": "a", "token": "t"}},
			want:   map[string]any{"inner": map[string]any{"label": "a", "token": RedactedSecretValue}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactSecretParams(tt.rt, tt.params); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RedactSecretParams() = %#v, want %#v", got, tt.want)
			}
		})
	}
	if tree := secretTree(reflect.TypeFor[string]()); tree != nil {
		t.Errorf("secretTree(string) = %#v, want nil for a type that is no struct", tree)
	}
}

// TestIsCredentialName_ReadsTheNameAsWords verifies the rule a free-form
// object's members are redacted by: a credential word anywhere, a
// credential's multi-word spelling, a trailing webhook, pass, pin,
// authorization or bearer, read in snake_case with camelCase, hyphens and
// dots as word breaks, and never a name whose last word makes it metadata
// about a credential, unless it ends in a spelling that is one whatever that
// word says, as a Vault AppRole's secret_id does.
func TestIsCredentialName_ReadsTheNameAsWords(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "password", want: true},
		{name: "api_token", want: true},
		{name: "jwt", want: true},
		{name: "sentry_dsn", want: true},
		{name: "client_key", want: true},
		{name: "recaptcha_private_key", want: true},
		{name: "eks_secret_access_key", want: true},
		{name: "apiKey", want: true},
		{name: "api-key", want: true},
		{name: "OAuth2.ClientSecret", want: true},
		{name: "webhook", want: true},
		{name: "slack_webhook", want: true},
		{name: "webhook_url", want: true},
		{name: "google_iap_service_account_json", want: true},
		{name: "diffblue_license_key", want: true},
		{name: "user_key", want: true},
		{name: "product_analytics_configurator_connection_string", want: true},
		{name: "minimum_password_length", want: true},
		{name: "secret_id", want: true},
		{name: "VAULT_SECRET_ID", want: true},
		{name: "DB_PASS", want: true},
		{name: "SMTP_PWD", want: true},
		{name: "ldap_passwd", want: true},
		{name: "pin", want: true},
		{name: "SIM_PIN", want: true},
		{name: "Authorization", want: true},
		{name: "proxy_authorization", want: true},
		{name: "bearer", want: true},
		{name: "pass_through", want: false},
		{name: "pin_to_top", want: false},
		{name: "external_authorization_classification_label", want: false},
		{name: "compass", want: false},
		{name: "google_iap_audience_client_id", want: false},
		{name: "webhook_events", want: false},
		{name: "token_expires_at", want: false},
		{name: "token_rotation_deadline", want: false},
		{name: "secret_name", want: false},
		{name: "username", want: false},
		{name: "key", want: false},
		{name: "keyboard", want: false},
		{name: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCredentialName(tt.name); got != tt.want {
				t.Errorf("IsCredentialName(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

// TestRedactSecretArguments_EncodeFailure_EchoesNull verifies the preview
// refuses to echo anything when the redacted arguments cannot be encoded,
// rather than falling back to the arguments that still carry the secret.
func TestRedactSecretArguments_EncodeFailure_EchoesNull(t *testing.T) {
	original := marshalRedactedArguments
	t.Cleanup(func() { marshalRedactedArguments = original })
	marshalRedactedArguments = func(any) ([]byte, error) { return nil, errors.New("encode failed") }

	got := RedactSecretArguments(reflect.TypeFor[secretParamsInput](), json.RawMessage(`{"token":"t0ps3cret"}`))
	if string(got) != "null" {
		t.Errorf("RedactSecretArguments() = %s, want null", got)
	}
}

// secretNamedTextPair is secretNamedPair with a text value, which
// jsonschema-go reflects as an object schema that could carry writeOnly; an
// any value reflects as the schema true, which cannot.
type secretNamedTextPair struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty" secret:"by_name"`
}

// secretModesSchemaInput is the part of secretModesInput jsonschema-go
// reflects into a served schema.
type secretModesSchemaInput struct {
	Variables map[string]string     `json:"variables,omitempty" secret:"values"`
	Tags      []string              `json:"tags,omitempty" secret:"values"`
	Config    map[string]any        `json:"config,omitempty" secret:"names"`
	Remote    string                `json:"remote,omitempty" secret:"url"`
	Inputs    []secretNamedTextPair `json:"inputs,omitempty"`
	Plain     secretPlainNested     `json:"plain"`
}

// TestInputSchemaForType_TagModes_MarkWhatIsWholelySecret verifies writeOnly
// lands where a mode makes a whole value secret, every value of a map and
// every element of a list, and not on a URL, a free-form object whose
// credentials are only part of it, a list of name and value pairs whose
// values are secret only under some names, or an object that holds no secret.
func TestInputSchemaForType_TagModes_MarkWhatIsWholelySecret(t *testing.T) {
	schema := inputSchemaForType(reflect.TypeFor[secretModesSchemaInput]())
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema has no properties: %v", schema)
	}
	writeOnly := func(t *testing.T, path ...string) bool {
		t.Helper()
		node := props
		for _, key := range path {
			next, isObject := node[key].(map[string]any)
			if !isObject {
				t.Fatalf("schema has no object at %v: %v", path, node)
			}
			node = next
		}
		return node["writeOnly"] == true
	}
	tests := []struct {
		name string
		path []string
		want bool
	}{
		{name: "variables values", path: []string{"variables", "additionalProperties"}, want: true},
		{name: "variables", path: []string{"variables"}, want: false},
		{name: "tags items", path: []string{"tags", "items"}, want: true},
		{name: "config", path: []string{"config"}, want: false},
		{name: "remote", path: []string{"remote"}, want: false},
		{name: "inputs value", path: []string{"inputs", "items", "properties", "value"}, want: false},
		{name: "inputs name", path: []string{"inputs", "items", "properties", "name"}, want: false},
		{name: "plain label", path: []string{"plain", "properties", "label"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := writeOnly(t, tt.path...); got != tt.want {
				t.Errorf("writeOnly at %v = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// secretLabel is a named string promoted by embedding, which encoding/json
// reads as a field named after the type rather than as members to promote.
type secretLabel string //nolint:unused // read only through reflection, as the walk under test reads it.

// secretEmbedCycle embeds a pointer to itself, the embed cycle Go allows and
// the member walk has to end, and a named string, which promotes nothing.
// Both embeds are read only through reflection, as the walk under test reads
// them.
type secretEmbedCycle struct {
	*secretEmbedCycle //nolint:unused // see the type comment.
	secretLabel       //nolint:unused // see the type comment.

	Token string `json:"token" secret:"true"`
}

// secretContainers holds secrets in the containers a struct can declare
// besides slices: a fixed-size array and a map of structs, an array tagged
// values, and a list of strings, whose elements no tree describes.
type secretContainers struct {
	Fixed  [2]secretCredentials         `json:"fixed"`
	ByKey  map[string]secretCredentials `json:"by_key"`
	Values [2]string                    `json:"values" secret:"values"`
	Tags   []string                     `json:"tags"`
}

// TestSecretTree_EveryContainerAndEmbed_IsWalked verifies the walk reads an
// array and a map of structs as it reads a slice, that values on an array
// redacts each element, that a list of plain strings carries no tree, and
// that an embed cycle and an embedded non-struct end the member walk rather
// than recursing or promoting anything.
func TestSecretTree_EveryContainerAndEmbed_IsWalked(t *testing.T) {
	containers := reflect.TypeFor[secretContainers]()
	t.Run("array and map of structs", func(t *testing.T) {
		got := RedactSecretParams(containers, map[string]any{
			"fixed":  []any{map[string]any{"access_key_id": "a", "secret_access_key": "s"}},
			"by_key": map[string]any{"k": map[string]any{"access_key_id": "a", "secret_access_key": "s"}},
			"values": []any{"v1", "v2"},
			"tags":   []any{"t1"},
		})
		want := map[string]any{
			"fixed":  []any{map[string]any{"access_key_id": "a", "secret_access_key": RedactedSecretValue}},
			"by_key": map[string]any{"k": map[string]any{"access_key_id": "a", "secret_access_key": RedactedSecretValue}},
			"values": []any{RedactedSecretValue, RedactedSecretValue},
			"tags":   []any{"t1"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("RedactSecretParams() = %#v, want %#v", got, want)
		}
	})
	t.Run("the struct holds a secret through each container", func(t *testing.T) {
		for _, field := range []string{"Fixed", "ByKey"} {
			t.Run(field, func(t *testing.T) {
				sf, _ := containers.FieldByName(field)
				if !typeHoldsSecret(sf.Type, map[reflect.Type]bool{}) {
					t.Errorf("typeHoldsSecret(%s) = false, want true", sf.Type)
				}
			})
		}
		if typeHoldsSecret(reflect.TypeFor[[]string](), map[reflect.Type]bool{}) {
			t.Error("typeHoldsSecret([]string) = true, want false")
		}
	})
	t.Run("embed cycle and embedded non-struct", func(t *testing.T) {
		got := RedactSecretParams(reflect.TypeFor[secretEmbedCycle](), map[string]any{"token": "t", "label": "l"})
		want := map[string]any{"token": RedactedSecretValue, "label": "l"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("RedactSecretParams() = %#v, want %#v", got, want)
		}
	})
}

// TestSecretHelpers_EdgeInputs_AreReadAsDocumented verifies the word reading
// of a name with a space and with a digit before a capital, a number under a
// name that ends in a multi-word credential spelling, a credential carried as
// an object or a list, raw arguments whose first value is null, and a schema
// that is missing, and a member read by its name and not by its being text.
func TestSecretHelpers_EdgeInputs_AreReadAsDocumented(t *testing.T) {
	t.Run("a text under another name", func(t *testing.T) {
		if got := objectMemberText(map[string]any{"description": "a text"}, "name"); got != "" {
			t.Errorf(`objectMemberText("name") = %q, want nothing`, got)
		}
	})
	t.Run("a text whose name differs in case", func(t *testing.T) {
		if got := objectMemberText(map[string]any{"Name": "a text"}, "name"); got != "a text" {
			t.Errorf(`objectMemberText("name") = %q, want "a text"`, got)
		}
	})
	t.Run("names", func(t *testing.T) {
		if got := credentialNameWordsOf("api key"); got != "api_key" {
			t.Errorf(`credentialNameWordsOf("api key") = %q, want "api_key"`, got)
		}
		if got := credentialNameWordsOf("oauth2Token"); got != "oauth2_token" {
			t.Errorf(`credentialNameWordsOf("oauth2Token") = %q, want "oauth2_token"`, got)
		}
		if !credentialNameEndsInCredential("pushover_user_key") {
			t.Error(`credentialNameEndsInCredential("pushover_user_key") = false, want true`)
		}
	})
	t.Run("carriers", func(t *testing.T) {
		if !credentialCarrierValue("settings", map[string]any{"a": "b"}) {
			t.Error("credentialCarrierValue(object) = false, want true")
		}
		if !credentialCarrierValue("settings", []any{"a"}) {
			t.Error("credentialCarrierValue(list) = false, want true")
		}
	})
	t.Run("raw arguments whose first value is null", func(t *testing.T) {
		if got := RedactSecretArguments(reflect.TypeFor[secretParamsInput](), json.RawMessage(`null 1`)); string(got) != "null" {
			t.Errorf("RedactSecretArguments(null 1) = %s, want null", got)
		}
	})
	t.Run("no schema", func(t *testing.T) {
		// Nothing to mark and nothing to panic on.
		markWriteOnlySecretNode(nil, &secretNode{leaf: true, holds: true})
	})
}
