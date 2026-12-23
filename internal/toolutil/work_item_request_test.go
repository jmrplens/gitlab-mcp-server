// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
)

// graphQLBody is the body of a GraphQL request as these tests read it back.
type graphQLBody struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// listBody is the list document client-go builds, reduced to the two places
// the filters are written at.
const listBody = `{"query":"query ListWorkItems($fullPath: ID!, $state: IssuableState) { namespace(fullPath: $fullPath) { workItems(state: $state) { nodes { id } } } }","variables":{"fullPath":"g/p","state":"opened"}}`

// completeRequest runs option over a POST carrying body and returns the body
// it is sent with.
func completeRequest(t *testing.T, option func(*retryablehttp.Request) error, body string) (graphQLBody, error) {
	t.Helper()
	req, err := retryablehttp.NewRequestWithContext(t.Context(), http.MethodPost, "https://gitlab.example.com/api/graphql", []byte(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if err = option(req); err != nil {
		return graphQLBody{}, err
	}
	raw, err := req.BodyBytes()
	if err != nil {
		t.Fatalf("read the body back: %v", err)
	}
	var sent graphQLBody
	if err = json.Unmarshal(raw, &sent); err != nil {
		t.Fatalf("decode the body: %v", err)
	}
	return sent, nil
}

// TestSendWorkItemFilters_Given_AreDeclaredPassedAndSent verifies each
// argument becomes a declared variable, an argument of the list and a value,
// beside what client-go wrote, and that a value the caller left out does not.
func TestSendWorkItemFilters_Given_AreDeclaredPassedAndSent(t *testing.T) {
	sent, err := completeRequest(t, SendWorkItemFilters(UnmodeledParams{
		"parentWildcardId": "NONE",
		"includeArchived":  new(false),
		"not[labelName]":   []string{"bug"},
		"not[weight]":      "",
		"workItemTypeIds":  []string{},
		"or[labelNames]":   []string(nil),
	}), listBody)
	if err != nil {
		t.Fatalf("SendWorkItemFilters: %v", err)
	}
	const wantQuery = "query ListWorkItems($fullPath: ID!, $includeArchived: Boolean, $not: NegatedWorkItemFilterInput, $parentWildcardId: WorkItemParentWildcardId, $state: IssuableState) " +
		"{ namespace(fullPath: $fullPath) { workItems(includeArchived: $includeArchived, not: $not, parentWildcardId: $parentWildcardId, state: $state) { nodes { id } } } }"
	if sent.Query != wantQuery {
		t.Errorf("query =\n%s\nwant\n%s", sent.Query, wantQuery)
	}
	want := map[string]any{
		"fullPath": "g/p", "state": "opened", "parentWildcardId": "NONE", "includeArchived": false,
		"not": map[string]any{"labelName": []any{"bug"}},
	}
	if !reflect.DeepEqual(sent.Variables, want) {
		t.Errorf("variables = %#v, want %#v", sent.Variables, want)
	}
}

// TestSendWorkItemFilters_NothingGiven_IsNoOption verifies a call without a
// filter leaves client-go's request alone.
func TestSendWorkItemFilters_NothingGiven_IsNoOption(t *testing.T) {
	if option := SendWorkItemFilters(UnmodeledParams{"parentWildcardId": "", "workItemTypeIds": []string{}}); option != nil {
		t.Error("got a request option for no filter at all")
	}
}

// TestSendWorkItemFilters_CannotComplete_FailsTheRequest verifies a request
// the option was not written for fails, rather than going out without the
// filter it was asked to carry.
func TestSendWorkItemFilters_CannotComplete_FailsTheRequest(t *testing.T) {
	filter := UnmodeledParams{"parentWildcardId": "NONE"}
	cases := []struct {
		name, body, want string
		filters          UnmodeledParams
	}{
		{"no document", `{"variables":{}}`, "no document or no variables", filter},
		{"no variables", `{"query":"query ListWorkItems($fullPath: ID!) { workItems() }"}`, "no document or no variables", filter},
		{"no JSON", `query`, "decode the request body", filter},
		{"no declaration", `{"query":"query Other { workItems() }","variables":{}}`, workItemListDeclaration, filter},
		{"no arguments", `{"query":"query ListWorkItems($fullPath: ID!) { x }","variables":{}}`, workItemListArguments, filter},
		{"two lists", `{"query":"query ListWorkItems($fullPath: ID!) { workItems() workItems() }","variables":{}}`, workItemListArguments, filter},
		{"sent by client-go", `{"query":"query ListWorkItems($fullPath: ID!) { workItems() }","variables":{"parentWildcardId":"ANY"}}`, "client-go sends parentWildcardId itself", filter},
		{"unknown argument", listBody, "invented is no argument", UnmodeledParams{"invented": "x"}},
		{"a key that names nothing", listBody, "names no param", UnmodeledParams{"not[": "x"}},
		{"a key inside a value", listBody, "place not[labelName]", UnmodeledParams{"not": "x", "not[labelName]": "y"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := completeRequest(t, SendWorkItemFilters(tc.filters), tc.body)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one that says %q", err, tc.want)
			}
		})
	}
}

// TestEditGraphQLRequest_UnreadableBody_FailsTheRequest verifies a body that
// cannot be read is an error of the request.
func TestEditGraphQLRequest_UnreadableBody_FailsTheRequest(t *testing.T) {
	broken := errors.New("broken body")
	// retryablehttp calls the reader once when the request is built, to size
	// it, so the reader fails from its second call on.
	calls := 0
	req, err := retryablehttp.NewRequestWithContext(t.Context(), http.MethodPost, "https://gitlab.example.com/api/graphql",
		retryablehttp.ReaderFunc(func() (io.Reader, error) {
			calls++
			if calls > 1 {
				return nil, broken
			}
			return strings.NewReader(listBody), nil
		}))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if err = SendWorkItemFilters(UnmodeledParams{"parentWildcardId": "NONE"})(req); !errors.Is(err, broken) {
		t.Errorf("error = %v, want the read error", err)
	}
}
