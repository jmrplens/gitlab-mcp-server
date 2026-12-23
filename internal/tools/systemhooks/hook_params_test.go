// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_params_test.go holds the params a system hook's create and edit send
// beside client-go's options: that each reaches GitLab as the caller gave it,
// that none is sent unasked, and what is refused before anything is sent.
package systemhooks

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// hookParamCase is one of the params client-go does not model, given on
// either call, with the body GitLab has to be sent for it.
type hookParamCase struct {
	name string
	add  AddInput
	edit EditInput
	want map[string]any
}

// hookParamCases gives the params one at a time, a false among them, since a
// flag set to false is a setting the caller asked for.
var hookParamCases = []hookParamCase{
	{
		name: "custom headers",
		add:  AddInput{CustomHeaders: []HookCustomHeaderInput{{Key: "X-Env", Value: "prod"}, {Key: "X-Team", Value: "core"}}},
		edit: EditInput{CustomHeaders: []HookCustomHeaderInput{{Key: "X-Env", Value: "prod"}, {Key: "X-Team", Value: "core"}}},
		want: map[string]any{"custom_headers": []any{
			map[string]any{"key": "X-Env", "value": "prod"}, map[string]any{"key": "X-Team", "value": "core"},
		}},
	},
	{
		name: "URL variables",
		add:  AddInput{URLVariables: []HookURLVariableInput{{Key: "tenant", Value: "acme"}}},
		edit: EditInput{URLVariables: []HookURLVariableInput{{Key: "tenant", Value: "acme"}}},
		want: map[string]any{"url_variables": []any{map[string]any{"key": "tenant", "value": "acme"}}},
	},
	{
		name: "successful deliveries",
		add:  AddInput{LogSuccessfulDeliveries: new(true)},
		edit: EditInput{LogSuccessfulDeliveries: new(true)},
		want: map[string]any{"log_successful_deliveries": true},
	},
	{
		name: "failed deliveries",
		add:  AddInput{LogFailedDeliveries: new(false)},
		edit: EditInput{LogFailedDeliveries: new(false)},
		want: map[string]any{"log_failed_deliveries": false},
	},
	{name: "none of them", want: map[string]any{}},
}

// TestAddAndEdit_ParamsClientGoDoesNotModel_AreSentAsGiven verifies that each
// param reaches POST /hooks and PUT /hooks/:hook_id under its own key and with
// the caller's value, alone, and that a call that gives none adds nothing.
func TestAddAndEdit_ParamsClientGoDoesNotModel_AreSentAsGiven(t *testing.T) {
	// The request under test is the write: what the guard asks, and when, is
	// held by its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	for _, tc := range hookParamCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("add", func(t *testing.T) {
				input := tc.add
				input.URL = testHookURL
				want := map[string]any{"url": testHookURL}
				maps.Copy(want, tc.want)
				assertHookBody(t, want, captureHookBody(t, func(client *gitlabclient.Client) error {
					_, err := Add(t.Context(), client, input)
					return err
				}))
			})
			t.Run("edit", func(t *testing.T) {
				input := tc.edit
				input.ID = 1
				assertHookBody(t, tc.want, captureHookBody(t, func(client *gitlabclient.Client) error {
					_, err := Edit(t.Context(), client, input)
					return err
				}))
			})
		})
	}
}

// assertHookBody holds a request body to exactly the keys and values want
// names.
func assertHookBody(t *testing.T, want map[string]any, body string) {
	t.Helper()
	var sent map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatalf("request body %q is not an object: %v", body, err)
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("request body = %v, want %v", sent, want)
	}
}

// TestAddAndEdit_AnIncompleteEntry_IsRefusedBeforeAnyRequest verifies that a
// header or a variable without its key or its value is refused by its place in
// the list, on both calls, with nothing sent and no value repeated.
func TestAddAndEdit_AnIncompleteEntry_IsRefusedBeforeAnyRequest(t *testing.T) {
	const secret = "s3cret-value"
	for _, tc := range []struct {
		name      string
		headers   []HookCustomHeaderInput
		variables []HookURLVariableInput
		want      string
	}{
		{name: "a header without a value", headers: []HookCustomHeaderInput{{Key: "X-Env", Value: secret}, {Key: "X-Team"}}, want: "custom_headers[1] needs both a key and a value"},
		{name: "a header without a key", headers: []HookCustomHeaderInput{{Value: secret}}, want: "custom_headers[0] needs both a key and a value"},
		{name: "a variable without a value", variables: []HookURLVariableInput{{Key: "tenant"}}, want: "url_variables[0] needs both a key and a value"},
		{name: "a variable without a key", variables: []HookURLVariableInput{{Key: "tenant", Value: secret}, {Value: secret}}, want: "url_variables[1] needs both a key and a value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, addErr := Add(t.Context(), client, AddInput{URL: testHookURL, CustomHeaders: tc.headers, URLVariables: tc.variables})
			_, editErr := Edit(t.Context(), client, EditInput{ID: 1, CustomHeaders: tc.headers, URLVariables: tc.variables})
			for call, err := range map[string]error{"system_hook_add": addErr, "system_hook_edit": editErr} {
				t.Run(call, func(t *testing.T) {
					if err == nil || !strings.Contains(err.Error(), call+": "+tc.want) {
						t.Fatalf("error = %v, want %q", err, call+": "+tc.want)
					}
					if strings.Contains(err.Error(), secret) {
						t.Errorf("error %q repeats a value", err)
					}
				})
			}
		})
	}
}

// TestEditInput_FieldDescriptions_SayWhatGitLabClearsOrRefuses holds the
// descriptions a caller plans an edit from to what the edit costs without a
// word in the answer: a new address clears the secret token
// (WebHooks::Hook#reset_token) with the headers and the variables, and an
// instance before 19.7 drops the logging flags, which leaves an edit of them
// alone with no parameters, a 400.
func TestEditInput_FieldDescriptions_SayWhatGitLabClearsOrRefuses(t *testing.T) {
	for field, wants := range map[string][]string{
		"URL":                     {"clears the hook's secret token unless the same edit sends token", "clears every custom header"},
		"Token":                   {"clears it when url changes"},
		"URLVariables":            {"first send a url without placeholders", "the hook's token if it has one", "custom_headers in a third"},
		"LogSuccessfulDeliveries": {"refuses an edit that sends nothing else"},
		"LogFailedDeliveries":     {"refuses an edit that sends nothing else"},
	} {
		t.Run(field, func(t *testing.T) {
			declared, ok := reflect.TypeFor[EditInput]().FieldByName(field)
			if !ok {
				t.Fatalf("EditInput has no field %s", field)
			}
			description := declared.Tag.Get("jsonschema")
			for _, want := range wants {
				t.Run(want, func(t *testing.T) {
					if !strings.Contains(description, want) {
						t.Errorf("description = %q, want it to say %q", description, want)
					}
				})
			}
		})
	}
}

// TestHookEntries_FieldDescriptions_StateTheFormGitLabHoldsThemTo holds the
// descriptions of a custom header and of a URL variable, on every input that
// takes one, to the form GitLab's schemas ask for
// (app/validators/json_schemas/web_hooks_custom_headers.json and
// web_hooks_url_variables.json): both names have the same one, and a header's
// value is refused with a space at either end.
func TestHookEntries_FieldDescriptions_StateTheFormGitLabHoldsThemTo(t *testing.T) {
	const name = "Letters, then digits if any, and further groups of letters and digits joined by a dot, an underscore or a hyphen"
	for _, tc := range []struct {
		input reflect.Type
		value string
	}{
		{input: reflect.TypeFor[HookCustomHeaderInput](), value: "no space at either end"},
		{input: reflect.TypeFor[SetCustomHeaderInput](), value: "no space at either end"},
		{input: reflect.TypeFor[HookURLVariableInput](), value: "2048 characters"},
		{input: reflect.TypeFor[SetURLVariableInput](), value: "2048 characters"},
	} {
		t.Run(tc.input.Name(), func(t *testing.T) {
			for field, want := range map[string]string{"Key": name, "Value": tc.value} {
				t.Run(field, func(t *testing.T) {
					declared, _ := tc.input.FieldByName(field)
					if description := declared.Tag.Get("jsonschema"); !strings.Contains(description, want) {
						t.Errorf("description = %q, want it to say %q", description, want)
					}
				})
			}
		})
	}
}

// TestEdit_CustomHeadersWithAURL_AreRefusedBeforeAnyRequest verifies that an
// edit does not send custom headers beside a URL: GitLab clears every custom
// header of a hook whose address changes, the ones of the same request
// included (WebHooks::Hook#reset_custom_headers), and answers 200. The
// refusal says which call comes first.
func TestEdit_CustomHeadersWithAURL_AreRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))

	_, err := Edit(t.Context(), client, EditInput{
		ID: 1, URL: "https://new.example/hook", CustomHeaders: []HookCustomHeaderInput{{Key: "X-Env", Value: "prod"}},
	})
	if err == nil || !strings.Contains(err.Error(), "send the url first, then custom_headers in a second edit") {
		t.Errorf("error = %v, want one that names the order of the two edits", err)
	}
}
