// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// glql_test.go covers the GLQL query, POST /glql, and the GLQL schema read,
// GET /glql/schema: the request each sends, what each publishes, the inputs
// the query refuses before any request, the correction each refusal points
// at, the raw request helpers, the two Markdown formatters and the specs.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// glqlAnswer is a GLQL answer as GitLab writes it: one issue, a field list
// and a next page.
const glqlAnswer = `{
	"data": {
		"count": 3,
		"nodes": [{"id": "gid://gitlab/Issue/1", "title": "First issue", "webUrl": "https://gitlab.example.com/g/p/-/issues/1",
			"author": {"username": "jane", "webUrl": "https://gitlab.example.com/jane"},
			"assignees": {"nodes": [{"username": "ann"}, {"username": "bob"}]}}],
		"pageInfo": {"endCursor": "eyJpZCI6IjEifQ", "hasNextPage": true, "hasPreviousPage": false, "startCursor": "eyJpZCI6IjEifQ"}
	},
	"error": null,
	"fields": [
		{"key": "title", "label": "Title", "name": "title", "field": "title"},
		{"key": "author", "label": "Author", "name": "author", "field": "author"},
		{"key": "assignees", "label": "Assignees", "name": "assignees", "field": "assignees"}
	],
	"success": true
}`

// TestGLQL_SendsTheQueryAndCursor_PublishesTheAnswer asserts the handler
// posts glql_yaml and after as a JSON body to /glql, and publishes the nodes,
// fields, count and page info GitLab answered under GitLab's own keys.
func TestGLQL_SendsTheQueryAndCursor_PublishesTheAnswer(t *testing.T) {
	const query = "fields: title,author,assignees\nlimit: 1\nquery: project = \"g/p\" AND type = Issue"
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodPost)
		if r.URL.Path != "/api/v4/glql" {
			t.Errorf("path = %q, want /api/v4/glql", r.URL.Path)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the body: %v", err)
		}
		var body map[string]string
		if err = json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body %q is not a JSON object of strings: %v", raw, err)
		}
		if want := map[string]string{"glql_yaml": query, "after": "cursor-1"}; !reflect.DeepEqual(body, want) {
			t.Errorf("body = %v, want %v", body, want)
		}
		testutil.RespondJSON(w, http.StatusOK, glqlAnswer)
	}))

	out, err := GLQL(t.Context(), client, GLQLInput{GLQLYAML: query, After: "cursor-1"})
	if err != nil {
		t.Fatalf("GLQL() error: %v", err)
	}
	if !out.Success || out.Data.Count != 3 || len(out.Data.Nodes) != 1 || len(out.Fields) != 3 {
		t.Fatalf("out = %+v, want a successful answer of one node, three fields and a count of 3", out)
	}
	if node, _ := out.Data.Nodes[0].(map[string]any); node["title"] != "First issue" {
		t.Errorf("node = %v, want the title GitLab sent", out.Data.Nodes[0])
	}
	if !out.Data.PageInfo.HasNextPage || out.Data.PageInfo.EndCursor != "eyJpZCI6IjEifQ" {
		t.Errorf("pageInfo = %+v, want the next page and its cursor", out.Data.PageInfo)
	}
	published, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{`"pageInfo"`, `"endCursor"`, `"hasNextPage"`, `"success"`, `"fields"`} {
		t.Run(key, func(t *testing.T) {
			if !strings.Contains(string(published), key) {
				t.Errorf("the published output carries no %s key: %s", key, published)
			}
		})
	}
	if strings.Contains(string(published), `"error"`) {
		t.Errorf("the published output carries the null error: %s", published)
	}
}

// TestGLQL_FirstPage_SendsNoCursor asserts a call without after sends none,
// so GitLab answers the first page.
func TestGLQL_FirstPage_SendsNoCursor(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "after") {
			t.Errorf("body = %s, want no after", raw)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"count":0,"nodes":null,"pageInfo":{}},"error":null,"fields":null,"success":true}`)
	}))

	out, err := GLQL(t.Context(), client, GLQLInput{GLQLYAML: "type = Issue"})
	if err != nil {
		t.Fatalf("GLQL() error: %v", err)
	}
	if out.Data.Nodes == nil || len(out.Data.Nodes) != 0 || out.Fields == nil {
		t.Errorf("out = %#v, want empty non-nil nodes and fields for null", out)
	}
}

// TestGLQL_InvalidInput_IsRefusedBeforeAnyRequest asserts a missing or blank
// query and one longer than GitLab accepts are refused with no request sent.
func TestGLQL_InvalidInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	cases := []struct {
		name  string
		input GLQLInput
		want  string
	}{
		{"missing", GLQLInput{}, "glql_yaml is required"},
		{"blank", GLQLInput{GLQLYAML: " \n\t"}, "glql_yaml is required"},
		{"too long", GLQLInput{GLQLYAML: strings.Repeat("a", maxGLQLYAMLBytes+1)}, "at most 10000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
			_, err := GLQL(t.Context(), client, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestGLQL_LongestQuery_IsSent asserts a query of exactly the byte limit is
// sent, so the refusal falls on the first byte past it.
func TestGLQL_LongestQuery_IsSent(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"data":{"count":0,"nodes":[],"pageInfo":{}},"fields":[],"success":true}`)
	}))
	if _, err := GLQL(t.Context(), client, GLQLInput{GLQLYAML: strings.Repeat("a", maxGLQLYAMLBytes)}); err != nil {
		t.Fatalf("GLQL() error = %v, want a query of exactly %d bytes sent", err, maxGLQLYAMLBytes)
	}
}

// TestGLQL_Refusals_NameTheirCorrection asserts each refusal GitLab answers
// with carries the correction it points at.
func TestGLQL_Refusals_NameTheirCorrection(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"syntax", http.StatusBadRequest, `{"error":"400 Bad request - Error: Unexpected token"}`, "search.glql_schema"},
		{"timeouts", http.StatusTooManyRequests, `{"error":"Query temporarily blocked due to repeated timeouts."}`, "narrow it"},
		{"forbidden", http.StatusForbidden, `{"message":"403 Forbidden"}`, "able to read the project or group"},
		{"old release", http.StatusNotFound, `{"message":"404 Not Found"}`, "release 18.7"},
		{"server error", http.StatusInternalServerError, `{"message":"500 Internal Server Error"}`, opGLQL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))
			_, err := GLQL(t.Context(), client, GLQLInput{GLQLYAML: "type = Issue"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestGLQL_ContextCancelled_SendsNothing asserts a context already ended
// stops the call before any request.
func TestGLQL_ContextCancelled_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := GLQL(testutil.CancelledCtx(t), client, GLQLInput{GLQLYAML: "type = Issue"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestGLQL_RequestCarriesTheCallersContext asserts the request carries the
// caller's context, so ending the call abandons it.
func TestGLQL_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := GLQL(ctx, client, GLQLInput{GLQLYAML: "type = Issue"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// glqlSchemaAnswer is a GLQL schema document as GitLab writes it, cut to one
// source with a standard and an analytics mode.
const glqlSchemaAnswer = `{
	"sources": [{"name": "WorkItems", "label": "work items", "modes": [
		{"mode": "Standard", "allowed_scopes": ["project", "group"], "multi_scope": false,
			"filter_fields": [{"name": "type", "aliases": ["workitemtype"], "value_types": [{"kind": "Enum", "operators": ["="], "values": ["Issue"]}]}, {"name": "label"}],
			"wildcard_filter_fields": [{"name": "customField", "syntax": "customField(\"Name\")"}],
			"display_fields": [{"name": "title"}, {"name": "assignee", "aliases": ["assignees"]}],
			"sort_fields": ["created", "updated"]},
		{"mode": "Analytics", "allowed_scopes": ["project"], "multi_scope": true, "dimensions": ["ref"], "metrics": ["totalCount"], "sort_fields": []},
		{"allowed_scopes": [7]}
	]}],
	"operators": [{"symbol": "!=", "name": "NotEqual", "label": "is not"}],
	"value_kinds": [{"name": "String", "description": "A quoted string."}],
	"reference_types": [{"name": "LabelRef", "symbol": "~", "example": "~frontend"}],
	"functions": [{"name": "startOfDay", "kind": "value", "description": "Start of a day.", "args": [{"name": "offset", "kind": "String"}, {"kind": "Number"}], "returns": "Date"}],
	"display_types": [{"name": "list", "description": "A bulleted list."}, {"name": "barChart", "description": "Bars.", "selections": [{"dimensions": 2, "metrics": {"min": 1, "max": 1}}, {"dimensions": 1, "metrics": {"min": 1}}]}],
	"version": "0.38.0"
}`

// TestGLQLSchema_ReadsTheDocument asserts the schema read sends a GET of
// /glql/schema with no query and publishes the whole document.
func TestGLQLSchema_ReadsTheDocument(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestMethod(t, r, http.MethodGet)
		if r.URL.Path != "/api/v4/glql/schema" || r.URL.RawQuery != "" {
			t.Errorf("request = %s?%s, want /api/v4/glql/schema with no query", r.URL.Path, r.URL.RawQuery)
		}
		testutil.RespondJSON(w, http.StatusOK, glqlSchemaAnswer)
	}))

	out, err := GLQLSchema(t.Context(), client, GLQLSchemaInput{})
	if err != nil {
		t.Fatalf("GLQLSchema() error: %v", err)
	}
	if out.Version != "0.38.0" || len(out.Sources) != 1 || len(out.Sources[0].Modes) != 3 {
		t.Fatalf("out = %+v, want version 0.38.0 and one source with three modes", out)
	}
	if len(out.Operators) != 1 || len(out.ValueKinds) != 1 || len(out.ReferenceTypes) != 1 || len(out.Functions) != 1 || len(out.DisplayTypes) != 2 {
		t.Errorf("vocabularies = %+v, want one of each and two display types", out)
	}
	if most := out.DisplayTypes[1].Selections[0].Metrics.Max; most == nil || *most != 1 {
		t.Errorf("first barChart selection max = %v, want 1", most)
	}
	if out.DisplayTypes[1].Selections[1].Metrics.Max != nil {
		t.Errorf("second barChart selection max = %v, want none", out.DisplayTypes[1].Selections[1].Metrics.Max)
	}
}

// TestGLQLSchema_Refusals_NameTheirCorrection asserts a 404, which an
// instance older than 19.3 answers, names the release, and any other refusal
// carries the operation.
func TestGLQLSchema_Refusals_NameTheirCorrection(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{"old release", http.StatusNotFound, "release 19.3"},
		{"server error", http.StatusInternalServerError, opGLQLSchema},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, `{"message":"refused"}`)
			}))
			_, err := GLQLSchema(t.Context(), client, GLQLSchemaInput{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestGLQLSchema_ContextCancelled_SendsNothing asserts a context already ended
// stops the read before any request.
func TestGLQLSchema_ContextCancelled_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	if _, err := GLQLSchema(testutil.CancelledCtx(t), client, GLQLSchemaInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestGLQLSchema_RequestCarriesTheCallersContext asserts the request carries
// the caller's context.
func TestGLQLSchema_RequestCarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	if _, err := GLQLSchema(ctx, client, GLQLSchemaInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

// TestRawRequests_UnbuildableRequest_IsReturned drives the one way NewRequest
// refuses either helper, a path it cannot unescape, which no input reaches
// since every caller passes a constant or an escaped path.
func TestRawRequests_UnbuildableRequest_IsReturned(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	var out map[string]any
	if err := rawPost(t.Context(), client, "glql/%zz", glqlRequest{}, &out); err == nil {
		t.Error("rawPost() error = nil, want the refusal of an unescapable path")
	}
	if err := rawGet(t.Context(), client, "glql/%zz", nil, &out); err == nil {
		t.Error("rawGet() error = nil, want the refusal of an unescapable path")
	}
}

// TestFormatGLQLMarkdown asserts the table takes its columns from the fields
// GitLab listed, links a title to its webUrl, renders nested users and
// connections, closes with the next page's cursor, and that an empty answer
// renders the empty sentence.
func TestFormatGLQLMarkdown(t *testing.T) {
	var out GLQLOutput
	if err := json.Unmarshal([]byte(glqlAnswer), &out); err != nil {
		t.Fatalf("decoding the fixture: %v", err)
	}
	t.Run("rows", func(t *testing.T) {
		assertMarkdownContains(t, FormatGLQLMarkdown(out),
			"## GLQL Results (3)",
			"| Title | Author | Assignees |",
			"[First issue](https://gitlab.example.com/g/p/-/issues/1)",
			"| @jane |",
			"@ann, @bob",
			"`eyJpZCI6IjEifQ`",
			actionSearchGLQL,
			actionSearchGLQLSchema,
			toolutil.HintPreserveLinks,
		)
	})
	t.Run("last page", func(t *testing.T) {
		last := out
		last.Data.PageInfo = GLQLPageInfo{}
		md := FormatGLQLMarkdown(last)
		if strings.Contains(md, "Cursor of the next page") || strings.Contains(md, "read the next page") {
			t.Errorf("a last page names a next page:\n%s", md)
		}
	})
	for name, page := range map[string]GLQLPageInfo{
		"a next page without a cursor": {HasNextPage: true},
		"a cursor without a next page": {EndCursor: "eyJpZCI6IjEifQ"},
	} {
		t.Run(name, func(t *testing.T) {
			half := out
			half.Data.PageInfo = page
			if md := FormatGLQLMarkdown(half); strings.Contains(md, "Cursor of the next page") {
				t.Errorf("%+v names a cursor to follow:\n%s", page, md)
			}
		})
	}
	t.Run("no fields listed", func(t *testing.T) {
		md := FormatGLQLMarkdown(GLQLOutput{Data: GLQLData{Count: 2, Nodes: []any{map[string]any{"state": "OPEN", "iid": "7"}, nil}}})
		if !strings.Contains(md, "| iid | state |") || !strings.Contains(md, "| 7 | OPEN |") {
			t.Errorf("markdown does not fall back to the node's sorted keys:\n%s", md)
		}
		if strings.Contains(md, toolutil.HintPreserveLinks) {
			t.Errorf("a table with no link carries the hint to keep links:\n%s", md)
		}
	})
	t.Run("a title without an address", func(t *testing.T) {
		md := FormatGLQLMarkdown(GLQLOutput{
			Data:   GLQLData{Count: 1, Nodes: []any{map[string]any{"title": "First issue", "webUrl": ""}}},
			Fields: []GLQLField{{Key: "title", Label: "Title", Name: "title"}},
		})
		if !strings.Contains(md, "| First issue |") {
			t.Errorf("markdown does not show the title as plain text:\n%s", md)
		}
		if strings.Contains(md, toolutil.HintPreserveLinks) {
			t.Errorf("a table with no link carries the hint to keep links:\n%s", md)
		}
	})
	t.Run("empty", func(t *testing.T) {
		if md := FormatGLQLMarkdown(GLQLOutput{}); md != toolutil.EmptyMessage("GLQL results") {
			t.Errorf("markdown = %q, want the empty-list sentence", md)
		}
	})
	t.Run("empty page of a larger answer", func(t *testing.T) {
		md := FormatGLQLMarkdown(GLQLOutput{Data: GLQLData{Count: 4}})
		if !strings.Contains(md, "4 match the query") {
			t.Errorf("markdown = %q, want the count of the whole answer", md)
		}
	})
	t.Run("registry", func(t *testing.T) {
		assertRegisteredFormatter(t, out, FormatGLQLMarkdown(out))
	})
}

// TestGLQLCellText asserts each JSON value a GLQL node holds renders as the
// text a cell shows.
func TestGLQLCellText(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"null", nil, ""},
		{"string", "opened", "opened"},
		{"bool", true, "true"},
		{"number", 245.5, "245.5"},
		{"number of several decimals", 0.125, "0.125"},
		{"list", []any{"a", nil, "b"}, "a, b"},
		{"connection", map[string]any{"nodes": []any{map[string]any{"title": "v1"}}}, "v1"},
		{"user", map[string]any{"username": "jane", "name": "Jane"}, "@jane"},
		{"label", map[string]any{"title": "", "name": "bug"}, "bug"},
		{"unnamed object", map[string]any{"count": 2.0}, `{"count":2}`},
		{"number kept as it was written", json.Number("9007199254740993"), "9007199254740993"},
		{"unmarshalable", map[string]any{"f": func() {}}, "map[f:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := glqlCellText(tc.value); !strings.HasPrefix(got, tc.want) {
				t.Errorf("glqlCellText(%v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

// TestFormatGLQLSchemaMarkdown asserts the schema renders each source's modes
// with their lists, and the vocabularies as tables.
func TestFormatGLQLSchemaMarkdown(t *testing.T) {
	var out GLQLSchemaOutput
	if err := json.Unmarshal([]byte(glqlSchemaAnswer), &out); err != nil {
		t.Fatalf("decoding the fixture: %v", err)
	}
	md := FormatGLQLSchemaMarkdown(out)
	assertMarkdownContains(t, md,
		"## GLQL Schema (version 0.38.0)",
		"### WorkItems (work items)",
		"**Standard mode**",
		"- Scopes: project, group",
		"- Filters: type, label",
		`- Wildcard filters: customField("Name")`,
		"- Display fields: title, assignee",
		"- Sort fields: created, updated",
		"**Analytics mode** (group and project accept a list of paths)",
		"- Dimensions: ref",
		"- Metrics: totalCount",
		"**Unnamed mode**",
		"| `!=` | NotEqual | is not |",
		"| `startOfDay(offset)` | value | Date | Start of a day. |",
		"| String | A quoted string. |",
		"| LabelRef | `~` | `~frontend` |",
		"| `list` | "+toolutil.BoolEmoji(false)+" | A bulleted list. |",
		"| `barChart` | "+toolutil.BoolEmoji(true)+" | Bars. |",
		actionSearchGLQL,
	)
	t.Run("bare document", func(t *testing.T) {
		bare := FormatGLQLSchemaMarkdown(GLQLSchemaOutput{Sources: []GLQLSchemaSource{{Name: "Jobs"}}})
		if !strings.HasPrefix(bare, "## GLQL Schema\n") || strings.Count(bare, "\n### ") != 1 || !strings.Contains(bare, "\n### Jobs\n") {
			t.Errorf("markdown of a bare document, want the one section of its source:\n%s", bare)
		}
	})
	t.Run("mode of a single scope", func(t *testing.T) {
		single := FormatGLQLSchemaMarkdown(GLQLSchemaOutput{Sources: []GLQLSchemaSource{{
			Name: "Jobs", Modes: []any{map[string]any{"mode": "Standard", "multi_scope": false}},
		}}})
		if !strings.Contains(single, "**Standard mode**\n") {
			t.Errorf("a mode of a single scope says it accepts several:\n%s", single)
		}
	})
	t.Run("a filter with no name", func(t *testing.T) {
		unnamed := FormatGLQLSchemaMarkdown(GLQLSchemaOutput{Sources: []GLQLSchemaSource{{
			Name: "Jobs", Modes: []any{map[string]any{
				"mode": "Standard", "filter_fields": []any{"type", map[string]any{"wildcard": true}, map[string]any{"name": "label"}},
			}},
		}}})
		if !strings.Contains(unnamed, "- Filters: type, label\n") {
			t.Errorf("a filter with neither a syntax nor a name leaves a gap in the list:\n%s", unnamed)
		}
	})
	t.Run("registry", func(t *testing.T) {
		assertRegisteredFormatter(t, out, md)
	})
}

// assertMarkdownContains asserts md holds each of wants, one subtest each.
func assertMarkdownContains(t *testing.T, md string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		})
	}
}

// assertRegisteredFormatter asserts the Markdown registry renders out as want,
// which is what holds the formatter to the registration in init.
func assertRegisteredFormatter(t *testing.T, out any, want string) {
	t.Helper()
	result := toolutil.MarkdownForResult(out)
	if result == nil || len(result.Content) != 1 {
		t.Fatalf("MarkdownForResult() = %+v, want one content block", result)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content block = %T, want *mcp.TextContent", result.Content[0])
	}
	if text.Text != want {
		t.Errorf("registered formatter rendered\n got %q\nwant %q", text.Text, want)
	}
}

// TestGLQLSpecs_Metadata pins what the catalog serves for the two GLQL
// actions: their names, individual tools, read-only Free routes, and the
// prose forms the audits read.
func TestGLQLSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/glql/schema" {
			testutil.RespondJSON(w, http.StatusOK, glqlSchemaAnswer)
			return
		}
		testutil.RespondJSON(w, http.StatusOK, glqlAnswer)
	}))
	specs := map[string]toolutil.ActionSpec{}
	for _, spec := range ActionSpecs(client) {
		specs[spec.Name] = spec
	}
	cases := []struct {
		name, tool, seeAlso string
		params              map[string]any
	}{
		{specGLQL, glqlTool, "See also: gitlab_search_glql_schema", map[string]any{"glql_yaml": "type = Issue"}},
		{specGLQLSchema, glqlSchemaTool, "See also: gitlab_search_glql.", map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := specs[tc.name]
			if !ok {
				t.Fatalf("no spec named %q", tc.name)
			}
			if !spec.ReadOnly || spec.Edition != "" || spec.OwnerPackage != "search" || spec.IndividualTool.Name != tc.tool {
				t.Errorf("spec = read-only %v, edition %q, owner %q, tool %q; want true, Free, search, %s",
					spec.ReadOnly, spec.Edition, spec.OwnerPackage, spec.IndividualTool.Name, tc.tool)
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, tc.seeAlso) {
				t.Errorf("description is not in the Returns:/See also: form: %q", desc)
			}
			if !slices.Contains(spec.Aliases, tc.tool) {
				t.Errorf("aliases = %v, want the individual tool among them", spec.Aliases)
			}
			result, err := spec.Route.Handler(t.Context(), tc.params)
			if err != nil || result == nil {
				t.Fatalf("Route.Handler() = %v, %v; want a result", result, err)
			}
		})
	}
}
