// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// proxy_graphql_test.go covers geo.proxy_graphql: the request it builds for
// GitLab's Geo GraphQL proxy, the documents it refuses before sending, the
// refusals it explains, and the card it renders.
package geo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// geoProxyAnswerJSON is a GraphQL answer a secondary gives for a query of its
// own Geo node, with one error beside the data.
const geoProxyAnswerJSON = `{
	"data": {"geoNode": {"name": "secondary", "primary": false}},
	"errors": [{
		"message": "Field 'missing' doesn't exist on type 'GeoNode'",
		"locations": [{"line": 1, "column": 22}],
		"path": ["geoNode", "missing"],
		"extensions": {"code": "undefinedField"}
	}]
}`

// TestProxyGraphQL_SendsTheQueryToTheSitesProxy verifies the request the
// action builds: a POST to the proxy route of the site the caller named, with
// the document, its variables and the operation name in the body under the
// keys GitLab's GraphqlController reads, and the answer passed back whole.
func TestProxyGraphQL_SendsTheQueryToTheSitesProxy(t *testing.T) {
	var sent map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/geo/node_proxy/7/graphql", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the body: %v", err)
		}
		if err = json.Unmarshal(raw, &sent); err != nil {
			t.Errorf("the body is not JSON: %v (%s)", err, raw)
		}
		testutil.RespondJSON(w, http.StatusOK, geoProxyAnswerJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ProxyGraphQL(context.Background(), client, ProxyGraphQLInput{
		ID:            7,
		Query:         "query Site($name: String) { geoNode(name: $name) { name primary missing } }",
		Variables:     map[string]any{"name": "secondary"},
		OperationName: "Site",
	})
	if err != nil {
		t.Fatalf("ProxyGraphQL error: %v", err)
	}

	want := map[string]any{
		"query":         "query Site($name: String) { geoNode(name: $name) { name primary missing } }",
		"variables":     map[string]any{"name": "secondary"},
		"operationName": "Site",
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("body sent = %v, want %v", sent, want)
	}
	node, _ := out.Data["geoNode"].(map[string]any)
	if node["name"] != "secondary" || node["primary"] != false {
		t.Errorf("data = %v, want the secondary's geoNode", out.Data)
	}
	if len(out.Errors) != 1 {
		t.Fatalf("errors = %v, want the one the site reported", out.Errors)
	}
	got := out.Errors[0]
	if got.Message != "Field 'missing' doesn't exist on type 'GeoNode'" ||
		!reflect.DeepEqual(got.Locations, []ProxyGraphQLLocation{{Line: 1, Column: 22}}) ||
		!reflect.DeepEqual(got.Path, []any{"geoNode", "missing"}) ||
		got.Extensions["code"] != "undefinedField" {
		t.Errorf("error = %+v, want every field of the one the site reported", got)
	}
	if out.siteID != 7 {
		t.Errorf("siteID = %d, want 7", out.siteID)
	}
}

// TestProxyGraphQL_OptionalFields_AreLeftOutOfTheBody verifies a query sent
// with no variables and no operation name carries the document alone, so
// GitLab is not handed an empty operation name to look for.
func TestProxyGraphQL_OptionalFields_AreLeftOutOfTheBody(t *testing.T) {
	var sent map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("the body is not JSON: %v", err)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"geoNode":null}}`)
	}))

	if _, err := ProxyGraphQL(context.Background(), client, ProxyGraphQLInput{ID: 1, Query: "{ geoNode { name } }"}); err != nil {
		t.Fatalf("ProxyGraphQL error: %v", err)
	}
	if want := map[string]any{"query": "{ geoNode { name } }"}; !reflect.DeepEqual(sent, want) {
		t.Errorf("body sent = %v, want %v", sent, want)
	}
}

// TestProxyGraphQL_Refusals_BeforeGitLabIsAsked verifies what the handler
// refuses on its own: no site, no document, and a document that would write,
// in any of the ways one can be spelled. The mock forbids every request, so
// each refusal can only be the handler's.
func TestProxyGraphQL_Refusals_BeforeGitLabIsAsked(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	tests := []struct {
		name  string
		input ProxyGraphQLInput
		want  string
	}{
		{name: "no id", input: ProxyGraphQLInput{Query: "{ geoNode { name } }"}, want: "id is required"},
		{name: "no query", input: ProxyGraphQLInput{ID: 1, Query: " \n\t"}, want: "query is required"},
		{name: "mutation", input: ProxyGraphQLInput{ID: 1, Query: "mutation { geoRegistriesUpdate(input: {}) { errors } }"}, want: "defines a mutation operation"},
		{name: "subscription", input: ProxyGraphQLInput{ID: 1, Query: "subscription { issueUpdated { id } }"}, want: "defines a subscription operation"},
		{name: "mutation after a query", input: ProxyGraphQLInput{ID: 1, Query: "query Q { geoNode { name } } mutation P { x }", OperationName: "Q"}, want: "defines a mutation operation"},
		{name: "mutation after a comment", input: ProxyGraphQLInput{ID: 1, Query: "# reads first\nmutation { x }"}, want: "defines a mutation operation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ProxyGraphQL(context.Background(), client, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
		})
	}
}

// TestProxyGraphQL_CancelledContext_RefusedBeforeGitLabIsAsked verifies a
// context that already ended is returned as it is, with nothing sent.
func TestProxyGraphQL_CancelledContext_RefusedBeforeGitLabIsAsked(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProxyGraphQL(testutil.CancelledCtx(t), client, ProxyGraphQLInput{ID: 1, Query: "{ geoNode { name } }"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the cancellation", err)
	}
}

// TestProxyGraphQL_Request_CarriesTheHandlersContext verifies the request is
// sent with the caller's context: the mock cancels it on arrival, and only a
// request that carried it is abandoned with context.Canceled.
func TestProxyGraphQL_Request_CarriesTheHandlersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{}}`)
	})
	if _, err := ProxyGraphQL(ctx, client, ProxyGraphQLInput{ID: 1, Query: "{ geoNode { name } }"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestProxyGraphQL_UnencodableVariables_RefusedBeforeSending verifies a
// variable the JSON encoder cannot write is reported as the request failing
// to build, with nothing sent.
func TestProxyGraphQL_UnencodableVariables_RefusedBeforeSending(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := ProxyGraphQL(context.Background(), client, ProxyGraphQLInput{
		ID: 1, Query: "query($v: Int) { geoNode { name } }", Variables: map[string]any{"v": make(chan int)},
	})
	if err == nil || !strings.Contains(err.Error(), proxyGraphQLOperation) {
		t.Errorf("error = %v, want the request's failure under %q", err, proxyGraphQLOperation)
	}
}

// TestProxyGraphQL_GitLabRefusals_CarryTheHintForTheirCause verifies each way
// GitLab refuses the forwarded query is explained by its own cause: a missing
// permission names the administrator, the 500 the route answers for every
// forwarding failure names the site's reachability, a 404 names the listing
// of sites, and any other status carries GitLab's message without a hint
// written for another cause.
func TestProxyGraphQL_GitLabRefusals_CarryTheHintForTheirCause(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		notWant string
	}{
		{name: "forbidden", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, want: "administrator's token"},
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, want: "administrator's token"},
		{
			name: "forwarding failed", status: http.StatusInternalServerError,
			body: `{"error":"An error occurred while processing the GraphQL request to the Geo node"}`,
			want: "geo.get_status",
		},
		{name: "no such site", status: http.StatusNotFound, body: `{"message":"404 GeoNode Not Found"}`, want: "verify id with geo.list"},
		{name: "bad request", status: http.StatusBadRequest, body: `{"message":"400 Bad request"}`, want: "400", notWant: "geo.list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, tt.body)
			}))
			_, err := ProxyGraphQL(context.Background(), client, ProxyGraphQLInput{ID: 3, Query: "{ geoNode { name } }"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to carry %q", err, tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Errorf("error = %v, want no hint naming %q", err, tt.notWant)
			}
		})
	}
}

// TestDefinitionKinds_ReadsTheKeywordOfEachTopLevelDefinition holds the lexer
// to GraphQL's lexical grammar where it decides what a definition is: a
// keyword inside a comment, a string, a block string, a selection set, an
// argument list or a default value is not one, and an operation named after
// a keyword is the operation its own keyword says.
func TestDefinitionKinds_ReadsTheKeywordOfEachTopLevelDefinition(t *testing.T) {
	tests := []struct {
		name     string
		document string
		want     []string
	}{
		{name: "bare selection set", document: "{ geoNode { name } }", want: []string{"query"}},
		{name: "named query", document: "query Q { a }", want: []string{"query"}},
		{name: "query named mutation", document: "query mutation { a }", want: []string{"query"}},
		{name: "query and mutation", document: "query Q { a } mutation M { b }", want: []string{"query", "mutation"}},
		{name: "fragment after a query", document: "query { ...F } fragment F on GeoNode { name }", want: []string{"query", "fragment"}},
		{name: "keyword in a comment", document: "# mutation { x }\n{ a }", want: []string{"query"}},
		{name: "comment ending on a carriage return", document: "# mutation\r{ a }", want: []string{"query"}},
		{name: "keyword in a string argument", document: `{ a(s: "} mutation { b") }`, want: []string{"query"}},
		{name: "escaped quote in a string", document: `{ a(s: "\" } mutation {") }`, want: []string{"query"}},
		{name: "keyword in a block string", document: "{ a(s: \"\"\"\n} mutation { b\n\"\"\") }", want: []string{"query"}},
		{name: "escaped triple quote in a block string", document: `{ a(s: """ \""" } mutation { """) }`, want: []string{"query"}},
		{name: "object default value", document: "query Q($v: In = {a: 1}) { a } mutation { b }", want: []string{"query", "mutation"}},
		{name: "list argument", document: "query { a(ids: [1, 2]) } subscription { b }", want: []string{"query", "subscription"}},
		{name: "unterminated string ends at its line", document: "{ a(s: \"open\n) } mutation { b }", want: []string{"query", "mutation"}},
		{name: "unterminated string at the end", document: `{ a(s: "open`, want: []string{"query"}},
		{name: "backslash at the end", document: `{ a(s: "open\`, want: []string{"query"}},
		{name: "unterminated block string", document: `{ a(s: """ open } mutation { b }`, want: []string{"query"}},
		{name: "stray closing brace", document: "} mutation { b }", want: []string{"mutation"}},
		{name: "names with digits and underscores", document: "query Q_1 { a } _x", want: []string{"query", "_x"}},
		{name: "comment that ends the document", document: "query Q { a } # mutation { b }", want: []string{"query"}},
		{name: "unterminated string ends at a carriage return", document: "{ a(s: \"open\r) } mutation { b }", want: []string{"query", "mutation"}},
		{name: "stray parenthesis before a mutation", document: "() mutation { b }", want: []string{"mutation"}},
		{name: "stray bracket before a mutation", document: "[] mutation { b }", want: []string{"mutation"}},
		{name: "a byte past the letters before a mutation", document: "| ~ \u00e9 mutation { b }", want: []string{"mutation"}},
		{name: "empty document", document: "", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := definitionKinds(tt.document); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("definitionKinds(%q) = %q, want %q", tt.document, got, tt.want)
			}
		})
	}
}

// TestFormatProxyGraphQLMarkdown_DataAndErrors verifies the card shows the
// site queried, each error with its path and location, and the data as JSON,
// with the error text escaped for its cell.
func TestFormatProxyGraphQLMarkdown_DataAndErrors(t *testing.T) {
	md := FormatProxyGraphQLMarkdown(ProxyGraphQLOutput{
		Data: map[string]any{"geoNode": map[string]any{"name": "secondary"}},
		Errors: []ProxyGraphQLError{{
			Message:   "bad | field",
			Locations: []ProxyGraphQLLocation{{Line: 1, Column: 22}, {Line: 2, Column: 3}},
			Path:      []any{"geoNode", float64(0), "missing"},
		}},
		siteID: 7,
	})
	for _, want := range []string{
		"## Geo Site GraphQL Answer",
		"**Site ID**: 7",
		"| Message | Path | Location |",
		"| bad &#124; field |",
		"geoNode.0.missing",
		"1:22, 2:3",
		"```json\n{\n  \"geoNode\": {\n    \"name\": \"secondary\"\n  }\n}\n```",
		"geo.get_status",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown lacks %q:\n%s", want, md)
			}
		})
	}
}

// TestFormatProxyGraphQLMarkdown_ErrorsWithoutData verifies an answer that
// carries errors alone shows them and no data section, and no note saying the
// answer was empty.
func TestFormatProxyGraphQLMarkdown_ErrorsWithoutData(t *testing.T) {
	md := FormatProxyGraphQLMarkdown(ProxyGraphQLOutput{Errors: []ProxyGraphQLError{{Message: "boom"}}})
	if !strings.Contains(md, "boom") || strings.Contains(md, "Data") || strings.Contains(md, "neither data nor errors") {
		t.Errorf("markdown = %s, want the error alone", md)
	}
	if strings.Contains(md, "Site ID") {
		t.Errorf("markdown = %s, want no site row for an output without one", md)
	}
}

// TestFormatProxyGraphQLMarkdown_EmptyAnswer verifies an answer with neither
// data nor errors says so rather than rendering an empty card.
func TestFormatProxyGraphQLMarkdown_EmptyAnswer(t *testing.T) {
	md := FormatProxyGraphQLMarkdown(ProxyGraphQLOutput{siteID: 2})
	if !strings.Contains(md, "The site answered with neither data nor errors.") {
		t.Errorf("markdown = %s, want the empty answer named", md)
	}
}

// TestPrettyJSON_FallsBackForAValueThatDoesNotEncode verifies the fallback
// for a value the JSON encoder refuses, which no decoded answer holds but a
// caller of the formatter could hand it.
func TestPrettyJSON_FallsBackForAValueThatDoesNotEncode(t *testing.T) {
	if got := prettyJSON(map[string]any{"a": 1}); got != "{\n  \"a\": 1\n}" {
		t.Errorf("prettyJSON = %q, want indented JSON", got)
	}
	if got := prettyJSON(map[string]any{"c": make(chan int)}); !strings.HasPrefix(got, "map[c:") {
		t.Errorf("prettyJSON = %q, want the Go rendering", got)
	}
}

// TestActionSpecs_ProxyGraphQL_IsAReadThatReachesTheRoute verifies the action
// is published as a read and that its catalog route decodes a model's
// arguments, sends the query and returns the typed answer.
func TestActionSpecs_ProxyGraphQL_IsAReadThatReachesTheRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/geo/node_proxy/4/graphql", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"geoNode":{"name":"s"}}}`)
	})
	byTool := geoSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, mux)))
	spec, ok := byTool["gitlab_geo_proxy_graphql"]
	if !ok {
		t.Fatal("no gitlab_geo_proxy_graphql spec")
	}
	if spec.Name != "proxy_graphql" || !spec.ReadOnly {
		t.Errorf("spec %s read-only %t, want proxy_graphql published as a read", spec.Name, spec.ReadOnly)
	}

	result, err := spec.Route.Handler(t.Context(), map[string]any{
		"id": 4, "query": "{ geoNode { name } }", "variables": map[string]any{}, "operation_name": "",
	})
	if err != nil {
		t.Fatalf("Route.Handler error: %v", err)
	}
	out, ok := result.(ProxyGraphQLOutput)
	if !ok {
		t.Fatalf("Route.Handler returned %T, want ProxyGraphQLOutput", result)
	}
	if node, _ := out.Data["geoNode"].(map[string]any); node["name"] != "s" {
		t.Errorf("data = %v, want the site's answer", out.Data)
	}
}
