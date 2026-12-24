// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestActionSpecs_OrderAndCount verifies that [ActionSpecs] returns
// exactly the specs wantNames lists, in that canonical order: the first six
// (status, schema, tools, dsl, query, graph_status) and then the reads added
// after them. Meta-tool and individual-tool projection rely on this order to
// map aliases and routes deterministically.
//
// The first alias on every spec is the individual tool name
// (gitlab_orbit_<name>); the spec may carry additional natural-language
// aliases for the dynamic find tool. The fifteen reads are read-only and the
// six mutations are not; the instance trial and the two excluded-group writes
// are self-managed-only and every other spec GitLab.com-only (issue 2083), and
// every spec is Premium/Ultimate-gated and marked OpenWorld.
func TestActionSpecs_OrderAndCount(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	specs := ActionSpecs(client)
	wantNames := []string{
		"status", "schema", "tools", "dsl", "query", "graph_status",
		"query_templates", "response_format", "command_list", "skill_list", "skill_get", "skill_file",
		"named_query", "context", "grep",
		"update", "start_trial", "instance_start_trial", "exclude_group", "unexclude_group", "update_settings",
	}
	// mutations are the specs that are not read-only, and destructiveMutations
	// the subset the surface dispatchers confirm before running.
	mutations := map[string]bool{
		"update": true, "start_trial": true, "instance_start_trial": true,
		"exclude_group": true, "unexclude_group": true, "update_settings": true,
	}
	// unexclude_group only deletes an exclusion and indexes nothing itself, so
	// it is not confirmed (issue 2083).
	destructiveMutations := map[string]bool{
		"update": true, "start_trial": true, "instance_start_trial": true, "exclude_group": true,
	}
	if len(specs) != len(wantNames) {
		t.Fatalf("ActionSpecs() len = %d, want %d", len(specs), len(wantNames))
	}
	for i, want := range wantNames {
		t.Run(want, func(t *testing.T) {
			assertOrbitActionSpec(t, i, specs[i], want, !mutations[want], destructiveMutations[want])
			assertOrbitInstanceClass(t, specs[i])
		})
	}
}

// selfManagedWrites are the Orbit writes GitLab offers an administrator of a
// self-managed or Dedicated instance and refuses on GitLab.com
// (ee/app/policies/ee/global_policy.rb, issue 2083).
var selfManagedWrites = map[string]bool{"instance_start_trial": true, "exclude_group": true, "unexclude_group": true}

// assertOrbitActionSpec holds one spec to the invariants
// [TestActionSpecs_OrderAndCount] checks: its name and canonical alias, its
// owner package and Premium gating, and its open-world, read-only and
// destructive flags. The instance class is [assertOrbitInstanceClass]'s.
func assertOrbitActionSpec(t *testing.T, i int, spec toolutil.ActionSpec, want string, wantReadOnly, wantDestructive bool) {
	t.Helper()
	if spec.Name != want {
		t.Fatalf("ActionSpecs()[%d].Name = %q, want %q", i, spec.Name, want)
	}
	if len(spec.Aliases) == 0 || spec.Aliases[0] != "gitlab_orbit_"+want {
		t.Fatalf("ActionSpecs()[%d].Aliases = %v, want first alias gitlab_orbit_%s", i, spec.Aliases, want)
	}
	if spec.OwnerPackage != "orbit" {
		t.Fatalf("ActionSpecs()[%d].OwnerPackage = %q, want orbit", i, spec.OwnerPackage)
	}
	if spec.Edition != "premium" {
		t.Fatalf("ActionSpecs()[%d] edition = %q, want premium", i, spec.Edition)
	}
	if !spec.OpenWorld {
		t.Fatalf("ActionSpecs()[%d] open_world:%t, want an open-world action", i, spec.OpenWorld)
	}
	if spec.ReadOnly != wantReadOnly {
		t.Fatalf("ActionSpecs()[%d] read_only:%t, want %t", i, spec.ReadOnly, wantReadOnly)
	}
	if spec.Destructive != wantDestructive {
		t.Fatalf("ActionSpecs()[%d] destructive:%t, want %t", i, spec.Destructive, wantDestructive)
	}
}

// assertOrbitInstanceClass holds a spec to the instance class this server
// serves it on: a write of [selfManagedWrites] is self-managed-only, and every
// other Orbit action is GitLab.com-only, never both.
func assertOrbitInstanceClass(t *testing.T, spec toolutil.ActionSpec) {
	t.Helper()
	wantSelfManaged := selfManagedWrites[spec.Name]
	if spec.SelfManagedOnly != wantSelfManaged || spec.GitLabDotComOnly == wantSelfManaged {
		t.Fatalf("%s instance class = dotcom:%t self_managed:%t, want self_managed:%t only", spec.Name, spec.GitLabDotComOnly, spec.SelfManagedOnly, wantSelfManaged)
	}
}

// TestActionSpecs_SelfManagedWrites_DescribeTheirReturnAndSiblings holds the
// individual tool of each self-managed write to what the surface quality
// audit asks of every tool served on a self-managed instance: its usage,
// then a Returns: clause and a See also: clause, with no semicolon, which
// strict MCP gateways refuse. Every other Orbit action, served on GitLab.com
// alone, keeps its usage as its description.
func TestActionSpecs_SelfManagedWrites_DescribeTheirReturnAndSiblings(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		t.Run(spec.Name, func(t *testing.T) {
			description := spec.IndividualTool.Description
			if !selfManagedWrites[spec.Name] {
				if description != "" {
					t.Errorf("IndividualTool.Description = %q, want empty so the usage is served", description)
				}
				return
			}
			if !strings.HasPrefix(description, spec.Usage+" Returns: ") {
				t.Errorf("IndividualTool.Description = %q, want the usage followed by a Returns: clause", description)
			}
			if !strings.Contains(description, " See also: gitlab_orbit_") {
				t.Errorf("IndividualTool.Description = %q, want a See also: clause naming an Orbit tool", description)
			}
			if strings.Contains(description, ";") {
				t.Errorf("IndividualTool.Description = %q carries a semicolon", description)
			}
		})
	}
}

// TestOrbitIndividualDescription_WithoutReturns_IsEmpty verifies that a
// mutation declaring no return gets no description of its own, and that one
// declaring a return without siblings ends on its Returns: clause.
func TestOrbitIndividualDescription_WithoutReturns_IsEmpty(t *testing.T) {
	if got := orbitIndividualDescription("Do it.", orbitMutateFlags{seeAlso: []string{"gitlab_x"}}); got != "" {
		t.Errorf("orbitIndividualDescription without returns = %q, want empty", got)
	}
	if got, want := orbitIndividualDescription("Do it.", orbitMutateFlags{returns: "the thing."}), "Do it. Returns: the thing."; got != want {
		t.Errorf("orbitIndividualDescription without seeAlso = %q, want %q", got, want)
	}
}

// TestActionSpecs_AliasesAndRelatedActions verifies that every orbit
// action spec carries the dynamic-surface aliases (the `kg.*` and
// `knowledge_graph.*` family) and the cross-references that let the
// LLM chain calls without re-discovering the catalog. Together with
// the canonical `{individualTool}` alias, every action must be
// reachable via at least one of the natural-language shorthands so
// the dynamic find tool can resolve queries like "kg query" or
// "knowledge graph schema".
//
// The check is per-spec rather than strictly "kg.<name>": some specs
// expose semantically richer shorthands (e.g. kg.indexing for
// graph_status) that the LLM is more likely to query. The contract
// enforced here is "every spec has at least one `kg.*` and one
// `knowledge_graph.*` alias, plus at least one RelatedAction".
func TestActionSpecs_AliasesAndRelatedActions(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	specs := ActionSpecs(client)
	if len(specs) != 21 {
		t.Fatalf("ActionSpecs() len = %d, want 21", len(specs))
	}
	for i, spec := range specs {
		hasKGAlias := false
		hasKnowledgeGraphAlias := false
		for _, alias := range spec.Aliases {
			if strings.HasPrefix(alias, "kg.") {
				hasKGAlias = true
			}
			if strings.HasPrefix(alias, "knowledge_graph.") {
				hasKnowledgeGraphAlias = true
			}
		}
		if !hasKGAlias {
			t.Fatalf("ActionSpecs()[%d] (%s) missing kg.* alias (full list: %v)", i, spec.Name, spec.Aliases)
		}
		if !hasKnowledgeGraphAlias {
			t.Fatalf("ActionSpecs()[%d] (%s) missing knowledge_graph.* alias (full list: %v)", i, spec.Name, spec.Aliases)
		}
		if len(spec.RelatedActions) == 0 {
			t.Fatalf("ActionSpecs()[%d] (%s) has no RelatedActions; LLM cannot chain calls", i, spec.Name)
		}
	}
	// Spot-check: query and graph_status expose the most useful related links.
	querySpec := specs[4]
	if !slices.Contains(querySpec.RelatedActions, "orbit.schema") {
		t.Fatalf("orbit.query RelatedActions = %v, want orbit.schema", querySpec.RelatedActions)
	}
	if !slices.Contains(querySpec.RelatedActions, "orbit.graph_status") {
		t.Fatalf("orbit.query RelatedActions = %v, want orbit.graph_status", querySpec.RelatedActions)
	}
	graphStatusSpec := specs[5]
	if !slices.Contains(graphStatusSpec.RelatedActions, "orbit.query") {
		t.Fatalf("orbit.graph_status RelatedActions = %v, want orbit.query", graphStatusSpec.RelatedActions)
	}
}

// TestActionSpecs_SearchAliases_ReachTheSearch holds the three search aliases
// to orbit.grep, the search GitLab.com serves over a group or project (issue
// 1586, Q-F5-16): they named orbit.query, which runs a graph query and
// searches nothing.
func TestActionSpecs_SearchAliases_ReachTheSearch(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	owner := map[string]string{}
	for _, spec := range ActionSpecs(client) {
		for _, alias := range spec.Aliases {
			owner[alias] = spec.Name
		}
	}
	for _, alias := range []string{"orbit.search", "kg.search", "knowledge_graph.search"} {
		t.Run(alias, func(t *testing.T) {
			if owner[alias] != "grep" {
				t.Errorf("alias %s belongs to %q, want grep", alias, owner[alias])
			}
		})
	}
}

// TestOrbit_QuerySpec_TeachesGQL verifies that what orbit.query serves a model
// about its one parameter is GQL, the language GitLab.com compiles every query
// in since 2026-10-15 (issue 1414): the usage line, the schema description of
// query, and its parameter guidance, whose example is a GQL statement
// GitLab.com answered. Every confusion names a rule of GQL a model gets wrong,
// and one says what a query sent as a JSON object is answered. Nothing served
// teaches the JSON DSL any longer. The other actions take no query and carry
// no guidance, but for the ones named beside it, whose own tests hold theirs.
func TestOrbit_QuerySpec_TeachesGQL(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	specs := ActionSpecs(client)
	guided := map[string]bool{"query": true, "skill_file": true, "named_query": true, "grep": true}
	for i, spec := range specs {
		if !guided[spec.Name] && spec.ParameterGuidance != nil {
			t.Errorf("ActionSpecs()[%d] (%s).ParameterGuidance = %v, want none", i, spec.Name, spec.ParameterGuidance)
		}
	}
	querySpec := specs[4]
	field, ok := reflect.TypeFor[QueryInput]().FieldByName("Query")
	if !ok {
		t.Fatal("QueryInput has no Query field")
	}
	guidance, ok := querySpec.ParameterGuidance["query"]
	if !ok {
		t.Fatalf("orbit.query ParameterGuidance = %v, want guidance for query", querySpec.ParameterGuidance)
	}

	// The first sentence is what a reader that shortens descriptions keeps
	// (llms-medium.txt keeps it, cut at 160 runes), so the two pointers are
	// held there and not merely somewhere in the line.
	firstSentence, _, _ := strings.Cut(querySpec.Usage, ". ")
	if n := utf8.RuneCountInString(firstSentence); n > 160 {
		t.Errorf("orbit.query usage's first sentence is %d runes, want at most 160 so a reader that cuts there keeps it whole: %q", n, firstSentence)
	}

	description := field.Tag.Get("jsonschema")
	confusions := strings.Join(guidance.CommonConfusions, "\n")
	served := []struct {
		name string
		text string
		want string
	}{
		{name: "the first sentence points at the language", text: firstSentence, want: "orbit.dsl"},
		{name: "the first sentence points at the schema", text: firstSentence, want: "orbit.schema"},
		{name: "the first sentence names GQL", text: firstSentence, want: "GQL"},
		{name: "usage names the statement", text: querySpec.Usage, want: "MATCH ... RETURN"},
		{name: "usage says a query is text", text: querySpec.Usage, want: "sent as text"},
		{name: "usage names the anchoring rule", text: querySpec.Usage, want: "bounded by its id or a literal property"},
		{name: "usage points at the refusal", text: querySpec.Usage, want: "message GitLab answers with"},
		{name: "description names GQL", text: description, want: "GQL text"},
		{name: "description points at the language", text: description, want: "orbit.dsl"},
		{name: "description points at the schema", text: description, want: "orbit.schema"},
		{name: "description gives the statement", text: description, want: "MATCH pattern [WHERE predicates] RETURN projections"},
		{name: "description gives an example", text: description, want: "MATCH (p:Project {full_path: 'gitlab-org/gitlab'}) RETURN p.id, p.full_path LIMIT 1"},
		{name: "description gives the relationship type syntax", text: description, want: "-[:IN_PROJECT]->"},
		{name: "description joins relationship types with |", text: description, want: "several types are joined by |, -[:IN_PROJECT|CONTAINS*1..3]->"},
		{name: "description names a shortest path's relationship types", text: description, want: "names its relationship types: GitLab.com refuses the wildcard -[*1..3]-> there"},
		{name: "description takes OR", text: description, want: "WHERE takes AND, OR and NOT"},
		{name: "description says OR does not bound a node", text: description, want: "a predicate inside OR or NOT bounds no node"},
		{name: "description gives an aggregation", text: description, want: "count(mr) AS mr_count"},
		{name: "description names where the vocabulary comes from", text: description, want: "orbit.schema lists the entities, properties and relationship types"},
		{name: "description says the JSON DSL is gone", text: description, want: "The JSON query DSL GitLab.com read before is gone"},
		{name: "description keeps the parameter required", text: description, want: ",required"},
		{name: "value source names GQL", text: guidance.ValueSource, want: "GQL text"},
		{name: "value source points at the language", text: guidance.ValueSource, want: "orbit.dsl"},
		{name: "value source points at the schema", text: guidance.ValueSource, want: "orbit.schema"},
		{name: "confusions bound a node", text: confusions, want: "LIMIT bounds nothing"},
		{name: "confusions give the colon", text: confusions, want: "Written without the colon, -[IN_PROJECT]-> declares a variable"},
		{name: "confusions join relationship types with |", text: confusions, want: "several types are joined by |, -[:IN_PROJECT|CONTAINS*1..3]->"},
		{name: "confusions take OR", text: confusions, want: "WHERE combines predicates on one node's properties with AND, OR and NOT"},
		{name: "confusions say OR does not bound a node", text: confusions, want: "a predicate inside OR or NOT bounds no node"},
		{name: "confusions refuse the clauses GitLab.com does not take", text: confusions, want: "XOR, RETURN DISTINCT, count(*), OPTIONAL MATCH, WITH and UNION are refused"},
		{name: "confusions page with SKIP and LIMIT", text: confusions, want: "A page is SKIP and LIMIT"},
		{name: "confusions name a shortest path's relationship types", text: confusions, want: "a wildcard -[*1..3]-> is refused there"},
		{name: "description pages with SKIP and LIMIT", text: description, want: "SKIP takes 0 to 10000 and LIMIT 1 to 1000"},
		{name: "confusions negate a list", text: confusions, want: "NOT p.visibility_level IN [...]"},
		{name: "confusions keep -- for neighbors", text: confusions, want: "The undirected -- is for the neighbors of one node"},
		{name: "confusions give a shortest path", text: confusions, want: "ANY SHORTEST"},
		{name: "confusions say what an object gets", text: confusions, want: "the JSON DSL GitLab.com removed, and is answered compile_error at line 1, column 1"},
	}
	for _, tt := range served {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.text, tt.want) {
				t.Errorf("served text = %q, want it to say %q", tt.text, tt.want)
			}
		})
	}

	// What the JSON DSL taught: a nodes list, an operator-keyed filter, the
	// version number. A served sentence teaching any of it again would send a
	// model to write the language GitLab.com refuses.
	retired := []string{"version 12", "nodes array", "query_type (", `{"starts_with"`, "rel_types required", `{"count": "mr"`}
	texts := []struct {
		name string
		text string
	}{
		{name: "usage", text: querySpec.Usage},
		{name: "description", text: description},
		{name: "value source", text: guidance.ValueSource},
		{name: "confusions", text: confusions},
		{name: "example", text: guidance.ExampleBinding},
	}
	for _, tt := range texts {
		t.Run("the "+tt.name+" teaches no JSON DSL", func(t *testing.T) {
			for _, gone := range retired {
				if strings.Contains(tt.text, gone) {
					t.Errorf("served %s %q still teaches the JSON DSL (%q)", tt.name, tt.text, gone)
				}
			}
		})
	}

	if guidance.ExampleBinding != queryExampleGQL {
		t.Errorf("query ExampleBinding = %q, want the GQL statement %q", guidance.ExampleBinding, queryExampleGQL)
	}
}

// TestActionSpecs_ResponseFormat_PublishesWhatEachRouteTakes holds the four
// actions that read an Orbit REST route to the formats that route takes, gql
// for the two queries alone, and to json, which every release before the enum
// published and the handler sends as raw. The scopes of orbit.grep stay open,
// since GitLab reads mr and MergeRequest as well as merge_requests.
func TestActionSpecs_ResponseFormat_PublishesWhatEachRouteTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"query.response_format":       {"raw", "llm", "gql", "json"},
		"named_query.response_format": {"raw", "llm", "gql", "json"},
		"context.response_format":     {"raw", "llm", "json"},
		"grep.response_format":        {"raw", "llm", "json"},
		"grep.scopes":                 nil,
	})
}

// TestResponseFormats_EveryPublishedOne_IsTheOneTheHandlerTakes holds the
// formats the schemas publish to the check of the handlers, both ways: each
// list of a kind of route is sent as GitLab names its values, json as raw, and
// a format of the other list alone is refused.
func TestResponseFormats_EveryPublishedOne_IsTheOneTheHandlerTakes(t *testing.T) {
	content := func(format string) (*gl.OrbitResponseFormatValue, error) {
		value, _, err := responseFormat(format, "response_format")
		return value, err
	}
	routes := []struct {
		name      string
		published []string
		read      func(string) (*gl.OrbitResponseFormatValue, error)
	}{
		{name: "content", published: contentFormats, read: content},
		{name: "query", published: queryFormats, read: queryResponseFormat},
	}
	for _, route := range routes {
		for _, format := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(contentFormats, queryFormats)))) {
			t.Run(route.name+" "+format, func(t *testing.T) {
				value, err := route.read(format)
				if !slices.Contains(route.published, format) {
					if err == nil {
						t.Fatalf("%q is taken as %s and not published", format, *value)
					}
					return
				}
				if err != nil {
					t.Fatalf("%q is published and refused: %v", format, err)
				}
				want := format
				if format == jsonFormatSynonym {
					want = "raw"
				}
				if string(*value) != want {
					t.Errorf("%q is sent as %q, want %q", format, *value, want)
				}
			})
		}
	}
}

// TestOrbit_QueryResponseFormat_NamesTheThreeFormats verifies that the schema
// description of orbit.query's response_format names the three formats
// POST /orbit/query takes, gql among them, that orbit.dsl, whose MCP tool
// takes two, says raw or llm, and that the two actions GitLab now answers
// through GraphQL say every value returns the one structured shape.
func TestOrbit_QueryResponseFormat_NamesTheThreeFormats(t *testing.T) {
	cases := []struct {
		name  string
		input reflect.Type
		want  string
	}{
		{name: "query", input: reflect.TypeFor[QueryInput](), want: "raw (structured JSON, the default here), llm (compact text) or gql (the result as a graph pattern table)"},
		{name: "dsl", input: reflect.TypeFor[DSLInput](), want: "Response format: raw or llm"},
		{name: "status", input: reflect.TypeFor[StatusInput](), want: "every value returns the same output"},
		{name: "graph_status", input: reflect.TypeFor[GraphStatusInput](), want: "every value returns the same output"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			field, ok := tc.input.FieldByName("ResponseFormat")
			if !ok {
				t.Fatalf("%s has no ResponseFormat field", tc.input)
			}
			if got := field.Tag.Get("jsonschema"); !strings.Contains(got, tc.want) {
				t.Errorf("%s response_format description = %q, want it to say %q", tc.name, got, tc.want)
			}
		})
	}
}

// TestOrbit_DSLRoute_NotFound_NamesTheQueryLanguage verifies the card a 404
// from the query command's route produces: it names the query language and
// the query_graph command it is read from, never the JSON DSL GitLab.com
// stopped serving.
func TestOrbit_DSLRoute_NotFound_NamesTheQueryLanguage(t *testing.T) {
	routes := newOrbitSpecsByTool(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	result, err := routes["gitlab_orbit_dsl"].Handler(t.Context(), map[string]any{})
	if err != nil {
		t.Fatalf("Route.Handler() error = %v, want nil", err)
	}
	callResult := toolutil.MarkdownForResult(result)
	if callResult == nil || len(callResult.Content) == 0 {
		t.Fatalf("MarkdownForResult() = %#v, want the not-found card", callResult)
	}
	text, ok := callResult.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.TextContent", callResult.Content[0])
	}
	for _, want := range []string{"GitLab Orbit Query Language Not Found", "query_graph command"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text.Text, want) {
				t.Errorf("card = %q, want it to say %q", text.Text, want)
			}
		})
	}
	if strings.Contains(text.Text, "DSL") {
		t.Errorf("card = %q, still names the JSON DSL", text.Text)
	}
}

// TestOrbit_DSLSpec_DescribesGQL verifies that orbit.dsl's usage line says it
// serves GQL, the language GitLab.com compiles queries in, rather than the
// JSON DSL schema GitLab.com no longer serves.
func TestOrbit_DSLSpec_DescribesGQL(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	dslSpec := ActionSpecs(client)[3]
	for _, want := range []string{"GQL", "query language", "JSON Schema of its input"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(dslSpec.Usage, want) {
				t.Errorf("orbit.dsl usage = %q, want it to say %q", dslSpec.Usage, want)
			}
		})
	}
	if strings.Contains(dslSpec.Usage, "DSL schema") {
		t.Errorf("orbit.dsl usage = %q, still promises the JSON DSL schema", dslSpec.Usage)
	}
}

// TestOrbit_QuerySchema_TakesTextOnEverySurface verifies that the query
// parameter is served as a string on every surface that carries a schema: the
// individual tool, and the meta tool's per-action schema in its full and
// compact modes, with the GQL example where the mode keeps examples. GitLab's
// query route declares the query a String, and refuses an object as "query is
// invalid" since gitlab-org/gitlab!261947 removed the JSON DSL on 2026-10-27;
// the schema took a string or an object until then (issue 1414).
func TestOrbit_QuerySchema_TakesTextOnEverySurface(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.com", "tok", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	want := "string"

	tool, err := toolutil.IndividualToolFromSpecs(ActionSpecs(client), "gitlab_orbit_query", toolutil.IndividualToolProjectionOptions{Description: "Run an Orbit query."})
	if err != nil {
		t.Fatalf("IndividualToolFromSpecs() error: %v", err)
	}
	individual, ok := tool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("individual input schema = %T, want a map", tool.InputSchema)
	}
	wantExamples := []any{queryExampleGQL}
	if got := schemaPropertyType(t, individual, "query"); !reflect.DeepEqual(got, want) {
		t.Errorf("individual query type = %#v, want %#v", got, want)
	}
	if got := propertySchema(t, individual, "query")["examples"]; !reflect.DeepEqual(got, wantExamples) {
		t.Errorf("individual query examples = %#v, want the GQL statement %#v", got, wantExamples)
	}

	routes := orbitActionSpecRoutes(t, client)
	modes := []struct {
		mode     string
		examples any
	}{
		// The compact mode keeps a property's type and enum and nothing else,
		// so it carries no example by its own design.
		{mode: toolutil.MetaParamSchemaFull, examples: wantExamples},
		{mode: toolutil.MetaParamSchemaCompact, examples: nil},
	}
	for _, tc := range modes {
		t.Run("meta "+tc.mode, func(t *testing.T) {
			params := metaActionParams(t, toolutil.BuildMetaToolSchema(routes, tc.mode), "query")
			if got := schemaPropertyType(t, params, "query"); !reflect.DeepEqual(got, want) {
				t.Errorf("meta %s query type = %#v, want %#v", tc.mode, got, want)
			}
			if got := propertySchema(t, params, "query")["examples"]; !reflect.DeepEqual(got, tc.examples) {
				t.Errorf("meta %s query examples = %#v, want %#v", tc.mode, got, tc.examples)
			}
		})
	}
}

// TestOrbit_MetaFullSchema_AcceptsGQLText verifies end to end that a GQL
// statement passed to the gitlab_orbit meta tool's query action, under the
// full parameter schema whose conditionals the SDK validates arguments
// against, reaches GitLab as the body's query string and comes back as a
// result rather than a validation error.
func TestOrbit_MetaFullSchema_AcceptsGQLText(t *testing.T) {
	restore := toolutil.SetMetaParamSchemaModeScoped(toolutil.MetaParamSchemaFull)
	t.Cleanup(restore)
	session := newOrbitMetaSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.AssertRequestPath(t, r, "/api/v4/orbit/query")
		var got struct {
			Query any `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if got.Query != projectByIDGQL {
			t.Errorf("query = %#v, want the GQL text %q", got.Query, projectByIDGQL)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"result":[],"query_type":"traversal","row_count":0}`)
	}))

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_orbit",
		Arguments: map[string]any{"action": "query", "params": map[string]any{"query": projectByIDGQL}},
	})
	if err != nil {
		t.Fatalf("CallTool() error: %v", err)
	}
	if result.IsError {
		t.Fatalf("gitlab_orbit query with GQL text = %#v, want a result", result.Content)
	}
}

// TestOrbit_MetaFullSchema_RefusesAJSONObject verifies the other half: a query
// written as a JSON object, the JSON DSL GitLab.com removed on 2026-10-27, is
// refused before anything is sent, since the query parameter is a string,
// rather than reaching GitLab to be answered "query is invalid".
func TestOrbit_MetaFullSchema_RefusesAJSONObject(t *testing.T) {
	restore := toolutil.SetMetaParamSchemaModeScoped(toolutil.MetaParamSchemaFull)
	t.Cleanup(restore)
	session := newOrbitMetaSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("handler should not be called for a query written as an object: %s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_orbit",
		Arguments: map[string]any{"action": "query", "params": map[string]any{"query": map[string]any{"query_type": "traversal"}}},
	})
	if err == nil && !result.IsError {
		t.Fatalf("gitlab_orbit query with a JSON object = %#v, want it refused", result.Content)
	}
}

// TestOrbit_DSLRoute_ReadsTheQueryCommandFromTheMCPEndpoint verifies the
// orbit.dsl route as a caller meets it: GitLab.com answers 404 at the two
// REST routes this action read before (GET /orbit/schema/dsl since issue 1414,
// GET /orbit/agent/commands since gitlab-org/gitlab!266009), and the route
// serves the query command's grammar from list_commands of the Orbit MCP
// endpoint, its card ending on the action that lists the entities a query
// names.
func TestOrbit_DSLRoute_ReadsTheQueryCommandFromTheMCPEndpoint(t *testing.T) {
	routes := newOrbitSpecsByTool(t, orbitSourcesHandler(t))

	result, err := routes["gitlab_orbit_dsl"].Handler(t.Context(), map[string]any{})
	if err != nil {
		t.Fatalf("Route.Handler() error: %v", err)
	}
	callResult := toolutil.MarkdownForResult(result)
	if callResult == nil || callResult.IsError || len(callResult.Content) == 0 {
		t.Fatalf("MarkdownForResult() = %#v, want the query language card", callResult)
	}
	text, ok := callResult.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.TextContent", callResult.Content[0])
	}
	for _, want := range []string{queryGraphGrammar, "Use action 'orbit.schema'"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text.Text, want) {
				t.Errorf("card = %q, want it to carry %q", text.Text, want)
			}
		})
	}
}

// TestOrbit_QueryRoute_SendsGQLTextAndExplainsARefusedObject verifies the
// orbit.query route as a caller meets it: GQL text passed as the query
// argument reaches GitLab as the body's query string, a JSON query written as
// text, which GitLab.com refuses for its language, is answered with the hint
// that it reads a query as GQL text, and a JSON object is refused before
// anything is sent, since the query is text.
func TestOrbit_QueryRoute_SendsGQLTextAndExplainsARefusedObject(t *testing.T) {
	var sent atomic.Int32
	routes := newOrbitSpecsByTool(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		var got struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if got.Query == projectByIDObjectText {
			testutil.RespondJSON(w, http.StatusBadRequest, `{"code":"compile_error","message":"schema violation: Orbit query syntax at line 1, column 1: expected Statement"}`)
			return
		}
		if got.Query != projectByIDGQL {
			t.Errorf("query = %#v, want the GQL text %q", got.Query, projectByIDGQL)
		}
		testutil.RespondJSON(w, http.StatusOK, `{"result":[],"query_type":"traversal","row_count":0}`)
	}))
	route := routes["gitlab_orbit_query"]

	if _, err := route.Handler(t.Context(), map[string]any{"query": projectByIDGQL}); err != nil {
		t.Fatalf("Route.Handler() with GQL text error: %v", err)
	}
	_, err := route.Handler(t.Context(), map[string]any{"query": projectByIDObjectText})
	if err == nil || !strings.Contains(err.Error(), "GitLab.com reads a query as GQL text, not as a JSON object") {
		t.Fatalf("Route.Handler() with JSON text error = %v, want the hint that GitLab.com reads GQL", err)
	}
	if _, err = route.Handler(t.Context(), map[string]any{"query": map[string]any{"query_type": "traversal"}}); err == nil {
		t.Fatal("Route.Handler() with a JSON object error = nil, want it refused")
	}
	if got := sent.Load(); got != 2 {
		t.Fatalf("requests sent = %d, want 2: the GQL text and the JSON text, and none for the object", got)
	}
}

// schemaPropertyType returns the type a schema's properties give name,
// failing the test when the schema has no such property.
func schemaPropertyType(t *testing.T, schema map[string]any, name string) any {
	t.Helper()
	return propertySchema(t, schema, name)["type"]
}

// propertySchema returns the schema a schema's properties give name, failing
// the test when the schema has no such property.
func propertySchema(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	properties, _ := schema["properties"].(map[string]any)
	property, ok := properties[name].(map[string]any)
	if !ok {
		t.Fatalf("schema properties = %v, want %q", properties, name)
	}
	return property
}

// servedGuidance returns the guidance the catalog serves for a parameter of
// an Orbit action, the default it fills in for a parameter with none included.
func servedGuidance(t *testing.T, action, parameter string) toolutil.ParameterGuidance {
	t.Helper()
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	for _, spec := range ActionSpecs(client) {
		if spec.Name == action {
			return toolutil.FillScopeParameterGuidanceSingle(spec).ParameterGuidance[parameter]
		}
	}
	t.Fatalf("ActionSpecs() holds no %s", action)
	return toolutil.ParameterGuidance{}
}

// metaActionParams returns the params schema a meta tool schema defines for
// action under $defs, failing the test when it defines none.
func metaActionParams(t *testing.T, schema map[string]any, action string) map[string]any {
	t.Helper()
	definitions, _ := schema["$defs"].(map[string]any)
	params, ok := definitions[action].(map[string]any)
	if !ok {
		t.Fatalf("meta schema $defs = %v, want a params schema for %q", definitions, action)
	}
	return params
}

// TestOrbit_ActionSpecs_Metadata verifies that every canonical Orbit
// ActionSpec carries the metadata required for projection: an
// `orbit` owner package, Premium/Ultimate edition gating with the instance
// class [assertOrbitInstanceClass] holds it to, and the expected individual
// tool alias.
func TestOrbit_ActionSpecs_Metadata(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "test-token", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	specs := ActionSpecs(client)
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		if spec.OwnerPackage != "orbit" {
			t.Fatalf("OwnerPackage for %s = %q, want orbit", spec.Name, spec.OwnerPackage)
		}
		if spec.Edition != "premium" {
			t.Fatalf("spec %s edition = %q, want premium", spec.Name, spec.Edition)
		}
		assertOrbitInstanceClass(t, spec)
		names = append(names, spec.IndividualTool.Name)
	}
	for _, want := range []string{
		"gitlab_orbit_status", "gitlab_orbit_schema", "gitlab_orbit_tools", "gitlab_orbit_dsl", "gitlab_orbit_query", "gitlab_orbit_graph_status",
		"gitlab_orbit_query_templates", "gitlab_orbit_response_format", "gitlab_orbit_command_list",
		"gitlab_orbit_skill_list", "gitlab_orbit_skill_get", "gitlab_orbit_skill_file",
		"gitlab_orbit_named_query", "gitlab_orbit_context", "gitlab_orbit_grep",
	} {
		t.Run(want, func(t *testing.T) {
			if !containsTool(names, want) {
				t.Fatalf("ActionSpecs() missing %s in %v", want, names)
			}
		})
	}
}

// TestOrbit_RegisterMeta_RegistersMetaTool verifies that the consolidated
// gitlab_orbit meta-tool is registered with the MCP server.
//
// The test registers the meta-tool and asserts that it appears in the tool list.
func TestOrbit_RegisterMeta_RegistersMetaTool(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.example.com", "test-token", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	registerOrbitMetaForTest(t, server, client)
	if names := registeredToolNames(t, server); !containsTool(names, "gitlab_orbit") {
		t.Fatalf("registered tools = %v, want gitlab_orbit present", names)
	}
}

// TestOrbit_RegisterMeta_UsesActionSpecs verifies that the route map the
// gitlab_orbit meta-tool is registered with holds, under each spec's name,
// the route that spec declared: same destructiveness, same input schema, same
// output schema.
//
// The map is compared with the specs it was built from. It used to be
// compared with a second copy of itself, which held nothing.
func TestOrbit_RegisterMeta_UsesActionSpecs(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("https://gitlab.com", "test-token", false)
	if err != nil {
		t.Fatalf("NewClientWithToken() error: %v", err)
	}
	got := orbitActionSpecRoutes(t, client)
	want := ActionSpecs(client)

	if len(got) != len(want) {
		t.Fatalf("registered orbit route count = %d, want %d", len(got), len(want))
	}
	for _, spec := range want {
		t.Run(spec.Name, func(t *testing.T) {
			gotRoute, ok := got[spec.Name]
			if !ok {
				t.Fatalf("registered meta routes missing %q", spec.Name)
			}
			if gotRoute.Destructive != spec.Route.Destructive {
				t.Fatalf("destructive = %t, want %t", gotRoute.Destructive, spec.Route.Destructive)
			}
			if !reflect.DeepEqual(gotRoute.InputSchema, spec.Route.InputSchema) {
				t.Fatal("input schema differs from ActionSpec projection")
			}
			if !reflect.DeepEqual(gotRoute.OutputSchema, spec.Route.OutputSchema) {
				t.Fatal("output schema differs from ActionSpec projection")
			}
		})
	}
}

// TestOrbit_RegisterMeta_CallThroughMCP verifies that the consolidated Orbit
// meta-tool dispatches an MCP status call through to the GitLab API.
//
// The test creates a meta-tool session and calls the status action, asserting a non-error result.
func TestOrbit_RegisterMeta_CallThroughMCP(t *testing.T) {
	session := newOrbitMetaSession(t, orbitSourcesHandler(t))

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_orbit",
		Arguments: map[string]any{"action": "status", "params": map[string]any{}},
	})
	if err != nil {
		t.Fatalf("CallTool() error: %v", err)
	}
	if result.IsError {
		t.Fatal("gitlab_orbit status returned error result")
	}
}

// TestOrbit_ActionSpecs_CallAllRoutes verifies that each individual Orbit
// route can be invoked through the canonical action specs.
//
// The test iterates all canonical tool routes, invokes each handler, and asserts a non-nil result.
func TestOrbit_ActionSpecs_CallAllRoutes(t *testing.T) {
	routes := newOrbitSpecsByTool(t, orbitSourcesHandler(t))

	tests := []struct {
		name string
		args map[string]any
	}{
		{name: "gitlab_orbit_status", args: map[string]any{}},
		{name: "gitlab_orbit_schema", args: map[string]any{}},
		{name: "gitlab_orbit_tools", args: map[string]any{}},
		{name: "gitlab_orbit_dsl", args: map[string]any{}},
		{name: "gitlab_orbit_query", args: map[string]any{"query": projectByIDGQL}},
		{name: "gitlab_orbit_graph_status", args: map[string]any{"full_path": "gitlab-org/gitlab"}},
		{name: "gitlab_orbit_query_templates", args: map[string]any{}},
		{name: "gitlab_orbit_response_format", args: map[string]any{}},
		{name: "gitlab_orbit_command_list", args: map[string]any{}},
		{name: "gitlab_orbit_skill_list", args: map[string]any{}},
		{name: "gitlab_orbit_skill_get", args: map[string]any{"name": "orbit"}},
		{name: "gitlab_orbit_skill_file", args: map[string]any{"name": "orbit", "path": "SKILL.md"}},
		{name: "gitlab_orbit_named_query", args: map[string]any{"name": "recent_merges"}},
		{name: "gitlab_orbit_context", args: map[string]any{"tokens": []any{"Job[14831871432]"}}},
		{name: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "namespace_id": 145841973}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route, ok := routes[tt.name]
			if !ok {
				t.Fatalf("routes map missing %q; registration dropped an individual tool", tt.name)
			}
			result, err := route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler() error: %v", err)
			}
			if result == nil {
				t.Fatalf("Route.Handler() returned nil for %s", tt.name)
			}
		})
	}
}

// TestOrbit_ActionSpecs_NotFoundReturnsInformationalResult verifies that
// Orbit 404 responses become informational MCP errors with setup guidance.
//
// The test mocks 404 responses for all routes and asserts that the markdown result is an informational error with guidance text.
func TestOrbit_ActionSpecs_NotFoundReturnsInformationalResult(t *testing.T) {
	routes := newOrbitSpecsByTool(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))

	tests := []struct {
		name string
		args map[string]any
	}{
		{name: "gitlab_orbit_status", args: map[string]any{}},
		{name: "gitlab_orbit_schema", args: map[string]any{}},
		{name: "gitlab_orbit_tools", args: map[string]any{}},
		{name: "gitlab_orbit_dsl", args: map[string]any{}},
		{name: "gitlab_orbit_query", args: map[string]any{"query": projectByIDGQL}},
		{name: "gitlab_orbit_graph_status", args: map[string]any{"full_path": "gitlab-org/gitlab"}},
		{name: "gitlab_orbit_skill_list", args: map[string]any{}},
		{name: "gitlab_orbit_skill_get", args: map[string]any{"name": "no-such-skill"}},
		{name: "gitlab_orbit_skill_file", args: map[string]any{"name": "orbit", "path": "missing.md"}},
		{name: "gitlab_orbit_named_query", args: map[string]any{"name": "recent_merges"}},
		{name: "gitlab_orbit_context", args: map[string]any{"tokens": []any{"Job[14831871432]"}}},
		{name: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "full_path": "acme-group"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route, ok := routes[tt.name]
			if !ok {
				t.Fatalf("routes map missing %q; registration dropped an individual tool", tt.name)
			}
			result, err := route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler() error = %v, want nil", err)
			}
			callResult := toolutil.MarkdownForResult(result)
			if callResult == nil || !callResult.IsError {
				t.Fatalf("MarkdownForResult() = %#v, want informational error result", callResult)
			}
			if len(callResult.Content) == 0 {
				t.Fatal("MarkdownForResult() content is empty, want Orbit not-found guidance")
			}
			textContent, ok := callResult.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("content type = %T, want *mcp.TextContent", callResult.Content[0])
			}
			if !strings.Contains(textContent.Text, "Not Found") || !strings.Contains(textContent.Text, "GitLab Orbit") {
				t.Fatalf("content = %q, want Orbit not-found guidance", textContent.Text)
			}
		})
	}
}

// TestOrbit_ActionSpecs_NotFound_NamesWhatGitLabDidNotFind holds the card of a
// 404 to what GitLab means by it on the route. An unknown named query is a
// 400 and an unresolved context token a 200 with found false, so a 404 there
// says Orbit is not served to the token's user and the card names the service.
// A search's is about the group or project it names (none GitLab finds, one
// the user cannot read or one whose top-level group Orbit is off for) or about
// Orbit being off for the user, whatever the target, so the card names the
// target, by the parameter that gave it, for both. Each card keeps the
// two checks on Orbit being served, and none of it says that what the caller
// sent does not exist when GitLab said nothing about it.
func TestOrbit_ActionSpecs_NotFound_NamesWhatGitLabDidNotFind(t *testing.T) {
	routes := newOrbitSpecsByTool(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	availability := []string{
		"Verify GitLab Orbit is enabled on GitLab.com for the requested token",
		"Check that the token can access a Knowledge Graph-enabled namespace or project",
	}

	tests := []struct {
		name string
		tool string
		args map[string]any
		want []string
		not  string
	}{
		{
			name: "a named query", tool: "gitlab_orbit_named_query", args: map[string]any{"name": "recent_merges"},
			want: []string{"GitLab Orbit Named Queries Not Found", "**named query service**"}, not: "recent_merges",
		},
		{
			name: "a context token", tool: "gitlab_orbit_context", args: map[string]any{"tokens": []any{"Job[14831871432]"}},
			want: []string{"GitLab Orbit Context Not Found", "**entity context service**"}, not: "14831871432",
		},
		{
			name: "a search of a full path, trimmed as it is sent", tool: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "namespace_id": 0, "full_path": " acme-group/missing "},
			want: []string{"GitLab Orbit Search Target Not Found", "**full_path acme-group/missing**"}, not: "seed",
		},
		{
			name: "a search of a group, its id decoded as a float", tool: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "namespace_id": float64(145841973)},
			want: []string{"GitLab Orbit Search Target Not Found", "**namespace_id 145841973**"}, not: "seed",
		},
		{
			name: "a search of a project, its id sent as text", tool: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "project_id": "83234203", "full_path": ""},
			want: []string{"GitLab Orbit Search Target Not Found", "**project_id 83234203**"}, not: "seed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := routes[tt.tool].Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("%s error = %v, want the not-found result", tt.tool, err)
			}
			card := toolutil.MarkdownForResult(result)
			if card == nil || !card.IsError || len(card.Content) == 0 {
				t.Fatalf("%s = %+v, want an informational error result", tt.tool, card)
			}
			text, ok := card.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("content type = %T, want *mcp.TextContent", card.Content[0])
			}
			if lacks := missingFrom(text.Text, append(tt.want, availability...)...); len(lacks) > 0 {
				t.Errorf("card lacks %q:\n%s", lacks, text.Text)
			}
			if strings.Contains(text.Text, tt.not) {
				t.Errorf("card says %q, which GitLab's 404 says nothing about:\n%s", tt.not, text.Text)
			}
		})
	}
}

// TestOrbit_ActionSpecs_ForbiddenStaysAnError verifies that the not-found
// wrapper every Orbit route carries converts a 404 and nothing else: a 403
// reaches the caller as the error it is, rather than as the not-found card.
// On the REST routes and the MCP endpoint, which GitLab.com answers 403 for an
// account Orbit is not served to since its general availability, it keeps the
// hint naming what Orbit needs; on the GraphQL endpoint, which answers an Orbit
// field it does not serve with null instead, a 403 is about the token or the
// account and carries no Orbit hint.
func TestOrbit_ActionSpecs_ForbiddenStaysAnError(t *testing.T) {
	routes := newOrbitSpecsByTool(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	tests := []struct {
		name     string
		args     map[string]any
		wantHint bool
	}{
		{name: "gitlab_orbit_status", args: map[string]any{}},
		{name: "gitlab_orbit_schema", args: map[string]any{}},
		{name: "gitlab_orbit_tools", args: map[string]any{}, wantHint: true},
		{name: "gitlab_orbit_dsl", args: map[string]any{}, wantHint: true},
		{name: "gitlab_orbit_query", args: map[string]any{"query": projectByIDGQL}, wantHint: true},
		{name: "gitlab_orbit_graph_status", args: map[string]any{"full_path": "gitlab-org/gitlab"}},
		{name: "gitlab_orbit_query_templates", args: map[string]any{}},
		{name: "gitlab_orbit_response_format", args: map[string]any{}, wantHint: true},
		{name: "gitlab_orbit_command_list", args: map[string]any{}, wantHint: true},
		{name: "gitlab_orbit_skill_list", args: map[string]any{}, wantHint: true},
		{name: "gitlab_orbit_skill_get", args: map[string]any{"name": "orbit"}, wantHint: true},
		{name: "gitlab_orbit_skill_file", args: map[string]any{"name": "orbit", "path": "SKILL.md"}, wantHint: true},
		{name: "gitlab_orbit_named_query", args: map[string]any{"name": "recent_merges"}, wantHint: true},
		{name: "gitlab_orbit_context", args: map[string]any{"tokens": []any{"Job[14831871432]"}}, wantHint: true},
		{name: "gitlab_orbit_grep", args: map[string]any{"search": "seed", "full_path": "acme-group"}, wantHint: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route, ok := routes[tt.name]
			if !ok {
				t.Fatalf("routes map missing %q; registration dropped an individual tool", tt.name)
			}
			result, err := route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("Route.Handler() = %#v with nil error, want the forbidden error", result)
			}
			if got := strings.Contains(err.Error(), orbitUnavailableHint); got != tt.wantHint {
				t.Fatalf("Route.Handler() error = %q, carries the Orbit availability hint = %t, want %t", err, got, tt.wantHint)
			}
			if _, notFound := result.(orbitNotFoundOutput); notFound {
				t.Fatalf("Route.Handler() = %#v, want no not-found card for a 403", result)
			}
		})
	}
}

// orbitActionSpecRoutes returns the ActionMap for all canonical Orbit ActionSpecs for use in meta-tool registration tests.
// It fails the test if ActionSpecsToMapWithError returns an error.
func orbitActionSpecRoutes(t *testing.T, client *gitlabclient.Client) toolutil.ActionMap {
	t.Helper()
	routes, err := toolutil.ActionSpecsToMapWithError(ActionSpecs(client))
	if err != nil {
		t.Fatalf("ActionSpecsToMapWithError() error = %v", err)
	}
	return routes
}

// registeredToolNames returns the list of tool names registered in the MCP server for test assertions.
// It connects a test client and server, lists tools, and returns their names.
func registeredToolNames(t *testing.T, server *mcp.Server) []string {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// newOrbitMetaSession creates a new MCP client session with the Orbit meta-tool registered for testing.
// It uses the provided HTTP handler for all Orbit API calls.
func newOrbitMetaSession(t *testing.T, handler http.Handler) *mcp.ClientSession {
	t.Helper()
	return newOrbitMCPSession(t, handler, func(server *mcp.Server, client *gitlabclient.Client) {
		registerOrbitMetaForTest(t, server, client)
	})
}

// newOrbitSpecsByTool returns a map of tool name to ActionRoute for all canonical Orbit ActionSpecs.
// It is used to test route invocation and error handling for all tools.
func newOrbitSpecsByTool(t *testing.T, handler http.Handler) map[string]toolutil.ActionRoute {
	t.Helper()
	client := testutil.NewTestClient(t, handler)
	routes := make(map[string]toolutil.ActionRoute)
	for _, spec := range ActionSpecs(client) {
		routes[spec.IndividualTool.Name] = spec.Route
	}
	return routes
}

// registerOrbitMetaForTest registers the gitlab_orbit meta-tool with the MCP server for use in meta-tool tests.
// It uses the canonical ActionSpecs and the analytics icon.
func registerOrbitMetaForTest(t *testing.T, server *mcp.Server, client *gitlabclient.Client) {
	t.Helper()
	toolutil.AddReadOnlyMetaTool(server, "gitlab_orbit", "Query GitLab Orbit context.", orbitActionSpecRoutes(t, client), toolutil.IconAnalytics, toolutil.MarkdownForResult)
}

// newOrbitMCPSession creates a new MCP client session and registers the Orbit meta-tool or other tools as needed for integration tests.
// It sets up in-memory transports and cleans up all resources after the test.
func newOrbitMCPSession(t *testing.T, handler http.Handler, registerFn func(*mcp.Server, *gitlabclient.Client)) *mcp.ClientSession {
	t.Helper()
	client := testutil.NewTestClient(t, handler)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	registerFn(server, client)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})
	return session
}

// containsTool reports whether the given tool name is present in the list of names.
func containsTool(names []string, want string) bool {
	return slices.Contains(names, want)
}
