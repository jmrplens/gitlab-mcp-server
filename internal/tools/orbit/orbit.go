// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ResponseFormatInput is the response_format selector of the actions that read
// the commands of GitLab's Orbit MCP endpoint with a raw and an llm answer:
// orbit.dsl and orbit.command_list through the list_commands tool, and
// orbit.response_format through the get_response_format command. The query
// takes a third value and declares its own field ([QueryInput.ResponseFormat]).
type ResponseFormatInput struct {
	// ResponseFormat selects the answer's shape. GitLab declares two values
	// (the format property of list_commands' input schema):
	//   - "raw": structured JSON
	//   - "llm": compact text optimized for LLM consumption
	//
	// "json" is accepted here as a synonym of "raw" and sent as "raw": it was
	// offered here as a value of its own until GitLab's refusal of it was
	// measured on the REST routes this action read before.
	//
	// When empty the handler asks for "raw", the default of the REST route
	// this action read until GitLab.com removed it on 2026-10-28; the MCP tool
	// defaults to llm.
	ResponseFormat string `json:"response_format,omitempty" jsonschema:"Response format: raw or llm (json is read as raw). When omitted, raw."`
}

// StructuredFormatInput is the response_format of the two Orbit actions GitLab
// now answers through GraphQL, orbit.status and orbit.graph_status. GraphQL
// has one shape, so the parameter is accepted for the callers that send it and
// changes nothing; a value the REST routes never took is still refused, so a
// typo is not read as a choice.
type StructuredFormatInput struct {
	// ResponseFormat is raw, llm or json, all answered with the structured
	// output. It is checked and not sent: GitLab's GraphQL API has no llm
	// rendering of the Orbit status or of a namespace's index.
	ResponseFormat string `json:"response_format,omitempty" jsonschema:"Accepted for compatibility: raw, llm or json. GitLab answers this through GraphQL, which has one structured shape, so every value returns the same output."`
}

// StatusInput holds parameters for retrieving Orbit service health.
type StatusInput struct {
	StructuredFormatInput
}

// SchemaInput holds parameters for retrieving the Orbit graph schema.
type SchemaInput struct {
	// Expand lists node names whose properties should be included in the
	// response. Without it the schema lists every node kind and edge kind
	// without the properties, which is most of the answer's size.
	Expand []string `json:"expand,omitempty" jsonschema:"Node names whose properties to include, for example Project or MergeRequest. Without it, nodes are listed without properties."`
	// Format selects the schema response shape: "raw" (GitLab's GraphQL
	// schema, the default) or "llm" (the compact text the get_graph_schema
	// command of GitLab's Orbit MCP endpoint answers), with "json" read as
	// "raw". Whichever of the two input names carries it, it means the same.
	Format string `json:"format,omitempty" jsonschema:"Schema response format: raw (structured, the default) or llm (compact text; json is read as raw)."`
	// ResponseFormat is an alias for Format. Must match Format when both are
	// set.
	ResponseFormat string `json:"response_format,omitempty" jsonschema:"Alias for format. Must match format when both are set."`
}

// ToolsInput is the input for listing the Orbit MCP tool manifest. The tool
// list takes no parameters; the type exists so the handler signature is
// uniform with the other Orbit handlers.
type ToolsInput struct{}

// DSLInput holds parameters for retrieving the Orbit query language.
type DSLInput struct {
	ResponseFormatInput
}

// DSLOutput is the query language GitLab.com compiles orbit.query in, as the
// Orbit command a graph query runs as describes it.
//
// GitLab.com reads every query as GQL since it turned orbit_gql_queries on for
// everyone at 01:06 UTC on 2026-10-15 (issue 1414). What it publishes for GQL
// is the query_graph command of the Orbit command catalog: a description of
// the grammar and the JSON Schema of the command's input. The catalog was
// served at GET /api/v4/orbit/agent/commands until gitlab-org/gitlab!266009
// removed the route on 2026-10-28; it is now the list_commands tool of the
// Orbit MCP endpoint, POST /api/v4/orbit/mcp, which answers the same list.
type DSLOutput struct {
	toolutil.HintableOutput
	// ResponseFormat echoes the response_format that was asked for ("raw" for
	// the command as a JSON object, "llm" for it as compact text), or nothing
	// when the caller chose none and the handler asked for raw.
	ResponseFormat string `json:"response_format,omitempty"`
	// FormattedText is the command as compact text, which is the whole of
	// GitLab's answer when the caller selected the "llm" response format.
	FormattedText string `json:"formatted_text,omitempty"`
	// Name is the name of the Orbit command a query runs as, query_graph,
	// under the key GitLab sends it with.
	Name string `json:"name,omitempty"`
	// Description is the grammar of the query language as the command
	// describes it.
	Description string `json:"description,omitempty"`
	// Parameters is the decoded JSON Schema of the command's input, whose
	// query property is the query text orbit.query sends.
	Parameters any `json:"parameters,omitempty"`
}

// QueryInput holds parameters for executing an Orbit Knowledge Graph query.
//
// The Query field is GQL text, the read-only subset of openCypher 9 syntax the
// Knowledge Graph compiles, which is the language GitLab.com reads every query
// in since it turned orbit_gql_queries on for everyone at 01:06 UTC on
// 2026-10-15. [DSL] describes it from what GitLab.com publishes. This server
// checks only that a query was given: GitLab compiles it and refuses what it
// cannot run with a message naming the line and column of the fault, which
// reaches the caller (toolutil's Workhorse query refusal). Rules written here
// would only go stale, which is what issue 1031 was.
//
// The query is text and nothing else, as GitLab declares it (`requires :query,
// type: String` in ee/lib/api/orbit/data.rb). gitlab-org/gitlab!261947, merged
// on 2026-10-27, removed the orbit_gql_queries flag and the JSON query DSL with
// it, and GitLab.com has since refused a query sent as a JSON object with 400
// {"error":"query is invalid"} before the Knowledge Graph sees it (measured
// 2026-10-29). This input took an object until then, forwarded so it would work
// if GitLab.com turned the flag back off (issue 1414); with the flag gone the
// object is an input GitLab refuses whatever it holds, so it is no longer
// taken. A JSON query written as text is still sent, since it is text, and
// [wrapQueryErr] answers GitLab's compile_error for it with an example of GQL.
//
// The statement, as the query_graph command describes it on GitLab.com
// (read 2026-10-29):
//
//	MATCH pattern [WHERE predicates]
//	[MATCH pattern [WHERE predicates] ...]
//	RETURN projections
//	[ORDER BY key [ASC | DESC]]
//	[SKIP rows] [LIMIT rows]
//
// Every node carries a label where it first appears, and at least one is
// bounded by its id or a literal property, inline or in WHERE; LIMIT is not a
// filter. A relationship type follows a colon, -[:IN_PROJECT]->, several
// types are joined by | (-[:IN_PROJECT|CONTAINS*1..3]->, answered 200 on
// 2026-10-26), a repeat is bounded (*1..3), and no path is longer than three
// hops. A traversal can leave the type out, -[*1..3]->, to follow any type,
// but a shortest path, MATCH path = ANY SHORTEST (a)-[:TYPE*1..3]->(b) RETURN
// path with both ends bounded, names its relationship types: GitLab.com
// refuses the wildcard there with "shortest paths require named relationship
// types" (measured 2026-10-29, issue 1528). WHERE combines predicates on one
// node's properties with AND and NOT. RETURN selects properties or whole
// nodes, and count, sum, avg, min and max aggregate, every other item
// becoming a group key; an aggregate is aliased and sorted by its alias, with
// one sort key. SKIP takes 0 to 10000 and LIMIT 1 to 1000, which replaced
// PAGE and AFTER (gitlab-org/orbit/knowledge-graph!2924, issue 1527). CALL
// db.schema() and CALL db.schema('Node') answer the ontology. The query type
// of the answer is inferred from the statement.
//
// Examples, each answered 200 by GitLab.com on 2026-10-29:
//
//	MATCH (p:Project {full_path: 'jmrp-oss/orbit-fixtures/kg-fixtures'}) RETURN p.id, p.full_path, p.name
//	MATCH (j:Job)-[:IN_PROJECT]->(p:Project) WHERE p.full_path STARTS WITH 'jmrp-oss/orbit-fixtures/' RETURN p, count(j) AS job_count ORDER BY job_count DESC
//	MATCH (p:Project {full_path: 'jmrp-oss/orbit-fixtures/kg-fixtures'})--(n) RETURN n
//
// A shortest path over a named relationship type, answered 200 on 2026-10-26:
//
//	MATCH path = ANY SHORTEST (mr:MergeRequest {source_branch: 'feature/restock-helper'})-[:IN_PROJECT*1..2]->(p:Project {full_path: 'jmrp-oss/orbit-fixtures/kg-fixtures'}) RETURN path
type QueryInput struct {
	Query string `json:"query" jsonschema:"Orbit query as GQL text, the read-only openCypher 9 based language GitLab.com compiles (orbit.dsl describes it). One statement: MATCH pattern [WHERE predicates] RETURN projections [ORDER BY key [ASC or DESC]] [SKIP n] [LIMIT n]. Label every node and anchor at least one by its id or a literal property, as in MATCH (p:Project {full_path: 'gitlab-org/gitlab'}) RETURN p.id, p.full_path LIMIT 1; LIMIT is not a filter. A relationship type follows a colon, -[:IN_PROJECT]->, several types are joined by |, -[:IN_PROJECT|CONTAINS*1..3]->, and a repeat is bounded, *1..3 at most. A shortest path, MATCH path = ANY SHORTEST (mr:MergeRequest {id: 1})-[:IN_PROJECT*1..3]->(p:Project {id: 2}) RETURN path, labels and anchors both ends and names its relationship types: GitLab.com refuses the wildcard -[*1..3]-> there. WHERE takes AND, OR and NOT on one node's properties, but a predicate inside OR or NOT bounds no node. count, sum, avg, min and max aggregate, and every other RETURN item groups; alias an aggregate and sort by the alias: RETURN p, count(mr) AS mr_count ORDER BY mr_count DESC. SKIP takes 0 to 10000 and LIMIT 1 to 1000. orbit.schema lists the entities, properties and relationship types a query names. The JSON query DSL GitLab.com read before is gone. GitLab refuses a query it cannot compile with a message naming the fault.,required"`
	// ResponseFormat selects the answer's shape. POST /orbit/query declares
	// a third value beside raw and llm, which is why this input carries its
	// own field rather than [ResponseFormatInput] (`values: %w[raw llm gql]`
	// in ee/lib/api/orbit/data.rb):
	//   - "raw": the structured envelope, sent when the field is omitted
	//   - "llm": compact text optimized for LLM consumption
	//   - "gql": the result as a graph pattern table, text like llm
	//
	// "json" is read as "raw", for the reason [ResponseFormatInput] gives.
	ResponseFormat string `json:"response_format,omitempty" jsonschema:"Response format: raw (structured JSON, the default here), llm (compact text) or gql (the result as a graph pattern table). json is read as raw."`
}

// GraphStatusInput holds parameters for retrieving Orbit graph indexing status.
type GraphStatusInput struct {
	// NamespaceID targets a group by ID. Mutually exclusive with ProjectID
	// and FullPath; exactly one of the three must be set.
	NamespaceID int64 `json:"namespace_id,omitempty" jsonschema:"Group ID to inspect. Set exactly one of namespace_id, project_id, or full_path."`
	// ProjectID targets a project by ID. Mutually exclusive with
	// NamespaceID and FullPath; exactly one of the three must be set.
	ProjectID int64 `json:"project_id,omitempty" jsonschema:"Project ID to inspect. Set exactly one of namespace_id, project_id, or full_path."`
	// FullPath targets a group or project by full path
	// (e.g. "gitlab-org/gitlab"). Mutually exclusive with NamespaceID
	// and ProjectID; exactly one of the three must be set.
	FullPath string `json:"full_path,omitempty" jsonschema:"Full path of a group or project to inspect, for example gitlab-org/gitlab. Set exactly one scope field."`
	StructuredFormatInput
}

// StatusComponent describes the health of one component of the Orbit service
// (OrbitServiceComponent in GitLab's GraphQL API).
type StatusComponent struct {
	// Name is the component, for example "clickhouse-graph" or "nats".
	Name string `json:"name,omitempty"`
	// Status is the component's health state, GitLab's
	// OrbitServiceComponent.state: HEALTHY, DEGRADED, UNHEALTHY, MIGRATING
	// or UNKNOWN.
	Status string `json:"status,omitempty"`
}

// StatusOutput is the health of the Orbit service, as GitLab's GraphQL API
// answers Query.orbit.serviceStatus.
//
// It used to be GET /api/v4/orbit/status, which gitlab-org/gitlab!265633
// removed on 2026-10-27. The fields GraphQL no longer sends are gone from the
// output: user.available (GitLab answers serviceStatus null to a user Orbit is
// not available to, which [Status] reports as an error), the nested system
// object, timestamp, formatted_text, and each component's replicas and
// metrics. The status and component status are GraphQL's state, asked under
// the output's names in the document.
type StatusOutput struct {
	toolutil.HintableOutput
	// Status is the overall health state of the Orbit service: HEALTHY,
	// DEGRADED, UNHEALTHY, MIGRATING or UNKNOWN.
	Status string `json:"status,omitempty"`
	// Version is the Orbit service version.
	Version string `json:"version,omitempty"`
	// Components are the health states of the service's components.
	Components []StatusComponent `json:"components,omitempty"`
}

// SchemaDomain is one domain of the Orbit graph schema and the node kinds in
// it, grouped from each node's domain in the order GitLab lists the nodes.
type SchemaDomain struct {
	// Name is the domain identifier (e.g. "core", "source_code").
	Name string `json:"name,omitempty"`
	// NodeNames are the node kinds in the domain.
	NodeNames []string `json:"node_names,omitempty"`
}

// SchemaEdge describes an Orbit graph edge kind.
type SchemaEdge struct {
	// Name is the edge kind, which a query uses as the relationship type
	// (e.g. "AUTHORED", "IN_PROJECT").
	Name string `json:"name,omitempty"`
	// Description is the human-readable edge summary.
	Description string `json:"description,omitempty"`
	// Variants are the pairs of node kinds the edge connects, GitLab's
	// endpoints.
	Variants []SchemaEdgeVariant `json:"variants,omitempty"`
}

// SchemaEdgeVariant describes one pair of node kinds an Orbit edge connects.
type SchemaEdgeVariant struct {
	// SourceType is the node kind at the start of the edge (e.g. "User").
	SourceType string `json:"source_type,omitempty"`
	// TargetType is the node kind at the end of the edge (e.g. "Issue").
	TargetType string `json:"target_type,omitempty"`
}

// SchemaNodeDisplay is how GitLab draws nodes of a kind.
type SchemaNodeDisplay struct {
	// Color is the hex color of the node kind.
	Color string `json:"color,omitempty"`
	// Size is the relative size of the node kind in a graph.
	Size int64 `json:"size,omitempty"`
}

// SchemaProperty is one property of a node kind: the name a query filters
// or returns, its type, and the values an enum takes.
type SchemaProperty struct {
	// Name is the property name.
	Name string `json:"name"`
	// DataType is the property's data type, for example String or Int.
	DataType string `json:"data_type,omitempty"`
	// Nullable reports whether the property can be empty.
	Nullable bool `json:"nullable"`
	// EnumValues are the values an enum property takes, empty otherwise.
	EnumValues []string `json:"enum_values,omitempty"`
	// TextSearchable reports whether the property is indexed for full-text
	// search, GitLab's OrbitSchemaProperty.textSearchable. It is a pointer
	// because GitLab sends null when it does not say, which is not the same
	// as false.
	TextSearchable *bool `json:"text_searchable,omitempty"`
	// DefaultColumn reports whether the property is returned by default when
	// a query returns the whole node, GitLab's OrbitSchemaProperty.defaultColumn.
	// It is a pointer for the same reason as TextSearchable.
	DefaultColumn *bool `json:"default_column,omitempty"`
}

// SchemaNode is one node kind of the Orbit graph schema.
type SchemaNode struct {
	// Name is the node kind, which a query uses as the node label.
	Name string `json:"name"`
	// Description is the human-readable node summary.
	Description string `json:"description,omitempty"`
	// Domain is the domain the node kind belongs to.
	Domain string `json:"domain,omitempty"`
	// PrimaryKey is the property that identifies a node.
	PrimaryKey string `json:"primary_key,omitempty"`
	// LabelField is the property shown as a node's label, GitLab's
	// labelProperty.
	LabelField string `json:"label_field,omitempty"`
	// Display is how GitLab draws nodes of the kind.
	Display *SchemaNodeDisplay `json:"display,omitempty"`
	// Properties are the node kind's properties, present only for the
	// nodes named in expand.
	Properties []SchemaProperty `json:"properties,omitempty"`
}

// SchemaOutput is the Orbit graph schema: GitLab's GraphQL Query.orbit.schema
// for the structured answer, and the get_graph_schema command of the Orbit MCP
// endpoint for the llm text.
//
// It used to be GET /api/v4/orbit/schema, which gitlab-org/gitlab!265633
// removed on 2026-10-27. Gone with it: schema_version, each domain's
// description, and each node's incoming_edges and outgoing_edges, which the
// edges list carries pair by pair. Added: each node's primary key, label
// property and display hints, typed where the REST answer was passed on
// undecoded.
type SchemaOutput struct {
	toolutil.HintableOutput
	// FormattedText is the schema as compact text, which is the whole of
	// GitLab's answer when the caller selected the "llm" format.
	FormattedText string `json:"formatted_text,omitempty"`
	// Domains are the domains of the node kinds, each with its nodes.
	Domains []SchemaDomain `json:"domains,omitempty"`
	// Nodes are the node kinds.
	Nodes []SchemaNode `json:"nodes,omitempty"`
	// Edges are the edge kinds.
	Edges []SchemaEdge `json:"edges,omitempty"`

	// partial counts the entries GitLab answered null, which the card names,
	// and is empty for a schema answered whole.
	partial string
}

// ToolDefinition describes one tool GitLab's Orbit MCP endpoint serves.
type ToolDefinition struct {
	// Name is the tool name as Orbit exposes it.
	Name string `json:"name,omitempty"`
	// Description is the tool's human-readable description.
	Description string `json:"description,omitempty"`
	// Parameters is the decoded JSON Schema for the tool's input, which
	// MCP's tools/list answers as inputSchema.
	Parameters any `json:"parameters,omitempty"`
	// Trusted is the trust flag GitLab sends beside each tool, absent when
	// GitLab sends none.
	Trusted *bool `json:"trusted,omitempty"`
}

// ToolsOutput is the tool list of GitLab's Orbit MCP endpoint.
type ToolsOutput struct {
	toolutil.HintableOutput
	// Tools is the list of MCP tools Orbit exposes.
	Tools []ToolDefinition `json:"tools,omitempty"`
}

// QueryOutput is the result envelope returned by Orbit query execution.
type QueryOutput struct {
	toolutil.HintableOutput
	// FormattedText is the text body returned by the server when the
	// caller selected the "llm" response format, or the graph pattern
	// table of the "gql" one.
	FormattedText string `json:"formatted_text,omitempty"`
	// Result is the decoded result envelope returned for the "raw"
	// response format, carried through as GitLab answered it. Its shape
	// depends on the statement: a traversal answers a list of row objects,
	// an aggregation a list of aggregation rows, a neighbors query the
	// neighbor expansion, and a path_finding query the matching paths. A
	// result is not always a JSON array: GitLab answers an object or a
	// string too, and CALL db.schema() answers the ontology, a fifth shape
	// beside the four query types. The field holds any of them, since
	// [decodeRaw] parses whatever GitLab sent without assuming a shape.
	Result any `json:"result,omitempty"`
	// QueryType echoes the query_type that produced this result
	// (traversal, aggregation, neighbors, or path_finding), carried through
	// as GitLab inferred it from the statement.
	QueryType string `json:"query_type,omitempty"`
	// RawQueryStrings are the SQL strings the server executed for
	// the request; useful for debugging slow or unexpected queries.
	RawQueryStrings []string `json:"raw_query_strings,omitempty"`
	// RowCount is the number of rows in the result envelope. A raw query
	// answers it on every call, and a zero count is the answer to a query
	// that matched nothing, so a raw answer publishes it even at zero: an
	// absent row_count there would read as "GitLab did not say" when it said
	// zero. The llm and gql formats answer only [FormattedText] and carry no
	// count at all, so RowCount is a pointer: nil for a formatted answer,
	// which omitempty leaves out rather than publishing a fabricated zero,
	// and set (including to zero) for a raw one.
	RowCount *int64 `json:"row_count,omitempty"`
}

// GraphStatusProjects describes the indexing progress of the projects in the
// group or project (OrbitIndexingProjects).
type GraphStatusProjects struct {
	// Indexed is the number of indexed projects.
	Indexed int64 `json:"indexed"`
	// TotalKnown is the number of projects known to Orbit.
	TotalKnown int64 `json:"total_known"`
	// Gaps is the number of projects that are not indexed, as GitLab's
	// gaps field counts them.
	Gaps int64 `json:"gaps"`
	// NotIndexed is the number of projects that are not indexed, as
	// GitLab's notIndexed field counts them.
	NotIndexed int64 `json:"not_indexed"`
	// Total is the number of projects known to Orbit, as GitLab's total
	// field counts them.
	Total int64 `json:"total"`
}

// GraphStatusDomainItem is the number of indexed items of one entity.
type GraphStatusDomainItem struct {
	// Name is the entity (e.g. "MergeRequest").
	Name string `json:"name,omitempty"`
	// Count is the number of indexed items of the entity.
	Count int64 `json:"count"`
}

// GraphStatusDomain is the number of indexed items in one domain.
type GraphStatusDomain struct {
	// Name is the domain (e.g. "code_review").
	Name string `json:"name,omitempty"`
	// Items are the counts of each entity in the domain.
	Items []GraphStatusDomainItem `json:"items,omitempty"`
}

// GraphStatusArea is the indexing state of one area of the graph.
type GraphStatusArea struct {
	// Name is the area (e.g. "source_code").
	Name string `json:"name,omitempty"`
	// State is the area's indexing state.
	State string `json:"state,omitempty"`
}

// GraphStatusIndexing describes the indexing state of the group or project.
type GraphStatusIndexing struct {
	// State is the indexing state: READY, INDEXING, NOT_STARTED, FAILED or
	// UNKNOWN.
	State string `json:"state,omitempty"`
	// LastCompletedAt is when Orbit last completed indexing the group or
	// project, empty until the first run completes.
	LastCompletedAt string `json:"last_completed_at,omitempty"`
	// Areas are the indexing states of each area.
	Areas []GraphStatusArea `json:"areas,omitempty"`
}

// The two Orbit access states under which GitLab.com serves a namespace's
// index and its queries, GitLab's OrbitAccessState: a group with Orbit access
// (from its plan, the Orbit promo add-on or the free beta, which reason names)
// and a group whose Orbit trial is running. Under every other state (UNLICENSED,
// NOT_CONFIGURED, TRIAL_ELIGIBLE, TRIAL_ENDED, TRIAL_NOT_ELIGIBLE and
// TRIAL_STATUS_UNAVAILABLE) the group has no access GitLab.com serves an index
// under, but the state does not decide the index on its own: GitLab reads the
// state from the add-on and from CustomersDot, and the index from the add-on
// and the trial GitLab recorded, which it ends up to an hour after CustomersDot
// does. So a trial CustomersDot could not report (TRIAL_STATUS_UNAVAILABLE),
// or one that has just ended (TRIAL_ENDED), can still come with its index.
const (
	AccessLicensed    = "LICENSED"
	AccessTrialActive = "TRIAL_ACTIVE"
)

// GraphStatusAccess is the Orbit access state of a top-level group, GitLab's
// OrbitAccess. The values are GitLab's enums as it spells them.
type GraphStatusAccess struct {
	// State is the group's access state, GitLab's OrbitAccessState: LICENSED,
	// TRIAL_ACTIVE, TRIAL_ELIGIBLE, TRIAL_ENDED, TRIAL_NOT_ELIGIBLE,
	// TRIAL_STATUS_UNAVAILABLE, UNLICENSED or NOT_CONFIGURED.
	State string `json:"state"`
	// Reason is the cause of a state that has more than one, GitLab's
	// OrbitAccessReason: where the access of a LICENSED group comes from
	// (PLAN, PROMO_ADD_ON or BETA), or why a group has none (FREE_PLAN,
	// NO_LICENSE, NO_ACCESS, TRIAL_EXPIRED or CREDITS_EXHAUSTED). Absent when
	// the state has one cause, for which GitLab sends null.
	Reason string `json:"reason,omitempty"`
	// TurnOnDenialReason is why the token's user cannot turn Orbit on for the
	// group, GitLab's OrbitTurnOnDenialReason: FORBIDDEN, TRIAL_REQUIRED,
	// PURCHASE_REQUIRED, TRIAL_ENDED or UNAVAILABLE. Absent when turning Orbit
	// on is allowed or it is already on.
	TurnOnDenialReason string `json:"turn_on_denial_reason,omitempty"`
}

// Serves reports whether this is an access state GitLab.com serves the group's
// index and its queries under: LICENSED or TRIAL_ACTIVE. A missing index under
// any other state is the access, not the graph; the index can still come under
// one of them for a while, as the constants above say.
func (a *GraphStatusAccess) Serves() bool {
	return a != nil && (a.State == AccessLicensed || a.State == AccessTrialActive)
}

// GraphStatusTrialCredits are the credits of an Orbit trial, GitLab's
// OrbitTrialCredits. Each is absent when GitLab sends null, and a remaining
// count of zero is published, since it is why a trial ended.
type GraphStatusTrialCredits struct {
	// Remaining is the number of trial credits left.
	Remaining *float64 `json:"remaining,omitempty"`
	// Total is the number of credits granted to the trial.
	Total *float64 `json:"total,omitempty"`
}

// GraphStatusTrialOffer is the terms of a new Orbit trial, GitLab's
// OrbitTrialOffer, which GitLab sends only to a user who can start one, and
// only when CustomersDot sends valid terms.
type GraphStatusTrialOffer struct {
	// DurationDays is the number of days a new trial lasts.
	DurationDays *int64 `json:"duration_days,omitempty"`
	// InitialCredits is the number of free credits a new trial starts with.
	InitialCredits *float64 `json:"initial_credits,omitempty"`
}

// GraphStatusTrial is the Orbit trial of a top-level group, GitLab's
// OrbitTrial, as GitLab reads it from CustomersDot.
type GraphStatusTrial struct {
	// State is the trial's state, GitLab's OrbitTrialState: ELIGIBLE,
	// NOT_ELIGIBLE, ACTIVE or ENDED.
	State string `json:"state"`
	// ExpiresOn is the last day of the trial, in UTC; absent before a trial
	// starts.
	ExpiresOn string `json:"expires_on,omitempty"`
	// Credits are the trial's credits.
	Credits *GraphStatusTrialCredits `json:"credits,omitempty"`
	// Offer is the terms of a new trial, absent unless the token's user can
	// start one and CustomersDot sends valid terms.
	Offer *GraphStatusTrialOffer `json:"offer,omitempty"`
}

// GraphStatusOutput is the Orbit indexing status of one group or project, as
// GitLab's GraphQL API answers Group.orbit and Project.orbit.
//
// It used to be GET /api/v4/orbit/graph_status, which gitlab-org/gitlab!264745
// removed on 2026-10-28 (issue 1516). Gone with it: formatted_text (GraphQL
// has no llm rendering), each count's state, and the last run's start, duration
// and error. Added: whether Orbit is on for the group and since when, the
// state of each area, two more project counts, and the Orbit access and trial
// of a top-level group, which decide since Orbit's general availability on
// 2026-10-29 whether GitLab.com serves the index at all.
type GraphStatusOutput struct {
	toolutil.HintableOutput
	// Enabled reports whether Orbit is turned on for the group's top-level
	// group; absent for a project, for which GitLab sends null.
	Enabled *bool `json:"enabled,omitempty"`
	// EnabledAt is when Orbit was turned on for the top-level group.
	EnabledAt string `json:"enabled_at,omitempty"`
	// Access is the Orbit access state of a top-level group, GitLab's
	// OrbitNamespace.access. GitLab answers it for a top-level group alone,
	// and null for a subgroup, a project and a token that cannot read the
	// group's Orbit setting, which takes the Owner role, so it is absent
	// there: the top-level group's full_path reports it to an Owner. An index
	// absent under a state other than LICENSED or TRIAL_ACTIVE is absent
	// because of the access ([GraphStatusAccess.Serves]).
	Access *GraphStatusAccess `json:"access,omitempty"`
	// Trial is the Orbit trial of a top-level group, GitLab's
	// OrbitNamespace.trial: null, and so absent, for a subgroup, a project, a
	// token that cannot read the trial, and when GitLab could not read it
	// from CustomersDot.
	Trial *GraphStatusTrial `json:"trial,omitempty"`
	// Projects is the indexing progress of the projects, GitLab's
	// indexing.projects. It, Domains and Indexing are absent when GitLab
	// serves no index: a group without Orbit access, Orbit turned off, or a
	// token below the Reporter role there.
	Projects *GraphStatusProjects `json:"projects,omitempty"`
	// Domains are the indexed item counts of each domain, GitLab's
	// itemCounts.domains.
	Domains []GraphStatusDomain `json:"domains,omitempty"`
	// Indexing is the indexing state.
	Indexing *GraphStatusIndexing `json:"indexing,omitempty"`
}

// HasIndex reports whether GitLab answered any part of the index: the indexing
// state, the project counts or the item counts.
func (o GraphStatusOutput) HasIndex() bool {
	return o.Indexing != nil || o.Projects != nil || len(o.Domains) > 0
}

// Query executes a read-only Orbit Knowledge Graph query on GitLab.com.
//
// Endpoint: POST /api/v4/orbit/query, one of the Orbit routes GitLab.com still
// serves after the GA removals. The query is forwarded as the caller wrote it,
// once it is known not to be blank: GQL text reaches GitLab as the body's
// query string, {"query": "<GQL text>"}. See [QueryInput] for the language.
// GitLab judges everything else, and a query it refuses comes back as a 400
// whose message says what to change, with [wrapQueryErr]'s hint pointing at
// the two actions that describe the language and the graph.
//
// GitLab infers the query type from the statement and answers it beside the
// result: traversal, aggregation, neighbors or path_finding.
//
// When response_format is omitted, the handler sends "raw" (structured
// JSON) explicitly rather than leaving the choice to GitLab's default,
// which is "raw" today (ee/lib/api/orbit/data.rb) and was not always.
// Structured JSON is strictly more useful for an MCP tool: the LLM can
// iterate over result nodes directly, the SDK decodes row_count, and
// downstream markdown formatters pretty-print the envelope. Callers who
// want the compact TOON text pass response_format="llm", and the graph
// pattern table "gql"; both are text GitLab answers whole, which
// client-go's QueryRaw hands back as it came.
func Query(ctx context.Context, client *gitlabclient.Client, input QueryInput) (QueryOutput, error) {
	if err := ctx.Err(); err != nil {
		return QueryOutput{}, err
	}
	if strings.TrimSpace(input.Query) == "" {
		return QueryOutput{}, toolutil.ErrFieldRequired("query")
	}
	format, err := queryResponseFormat(input.ResponseFormat)
	if err != nil {
		return QueryOutput{}, err
	}
	request := &gl.OrbitQueryRequest{Query: encodeQuery(input.Query), ResponseFormat: format}
	if *format != gl.OrbitResponseFormatRaw {
		var text bytes.Buffer
		_, err = client.GL().Orbit.QueryRaw(request, &text, gl.WithContext(ctx))
		if err != nil {
			return QueryOutput{}, wrapQueryErr(err, input.Query)
		}
		return QueryOutput{FormattedText: text.String()}, nil
	}

	result, _, err := client.GL().Orbit.Query(request, gl.WithContext(ctx))
	if err != nil {
		return QueryOutput{}, wrapQueryErr(err, input.Query)
	}
	return convertQuery(result), nil
}

// queryFormatGQL is the response format POST /orbit/query takes and no other
// Orbit route does: the result as a graph pattern table, text written by
// writeLLMResultResponse in workhorse/internal/orbit/sendquery.go like the llm
// answer. client-go declares raw and llm only, and its format type is a
// string, so the value is spelled here.
const queryFormatGQL gl.OrbitResponseFormatValue = "gql"

// The response formats GitLab's Orbit routes take (ee/lib/api/orbit/data.rb at
// 19.7.0-ee), the graph pattern table a query's alone, and json, which this
// server sends as raw. The input schemas publish these lists, and
// [responseFormat] and [queryResponseFormat] refuse what is not in them.
var (
	contentFormats = []string{string(gl.OrbitResponseFormatRaw), string(gl.OrbitResponseFormatLLM), jsonFormatSynonym}
	queryFormats   = []string{string(gl.OrbitResponseFormatRaw), string(gl.OrbitResponseFormatLLM), string(queryFormatGQL), jsonFormatSynonym}
)

// errQueryFormat is what [queryResponseFormat] answers for a format the query
// route does not take.
var errQueryFormat = errors.New("invalid response_format: use raw, llm or gql")

// queryResponseFormat normalizes the response format of a query to one of
// [queryFormats] as GitLab names it, raw when the caller chose none (see
// [Query]). It never answers nil without an error.
func queryResponseFormat(format string) (*gl.OrbitResponseFormatValue, error) {
	normalized := normalizedFormat(format)
	if normalized == "" {
		raw := gl.OrbitResponseFormatRaw
		return &raw, nil
	}
	if !slices.Contains(queryFormats, normalized) {
		return nil, errQueryFormat
	}
	return sentFormat(normalized), nil
}

// encodeQuery returns the query as the JSON string the body carries, which
// GitLab.com compiles as GQL. Everything about the text is GitLab's to judge,
// and GitLab's own refusal names the fault it finds: the rules this used to
// hold a query to were written for an older shape of the JSON DSL and refused
// the one neighbors query GitLab ran (issue 1031).
func encodeQuery(query string) json.RawMessage {
	// json.Marshal of a string cannot fail: invalid UTF-8 is replaced rather
	// than refused. There is therefore no error here to report and no branch
	// worth carrying for one.
	encoded, _ := json.Marshal(query) //nolint:errchkjson // see above
	return encoded
}

// orbitQueryOp is the operation a [Query] failure is reported under.
const orbitQueryOp = "orbit_query"

// queryRefusedHint follows a query GitLab refused with 400. The refusal
// carries GitLab's account of the fault when it compiled the query against
// the language or the ontology, so the hint names where the vocabulary of a
// correction comes from rather than guessing at the fault itself. It is one
// literal: a constant joined from two has an operator gremlins mutates and
// no coverage block to place it in, so it reads as a mutant no test reaches.
const queryRefusedHint = "correct the query where GitLab's message points. orbit.dsl serves the query language and orbit.schema the entities, properties and relationship types it accepts"

// queryObjectRefusedHint follows a query written as a JSON object that GitLab
// refused for its language rather than for what it asked.
const queryObjectRefusedHint = "GitLab.com reads a query as GQL text, not as a JSON object. Send a GQL statement, such as MATCH (p:Project {full_path: 'gitlab-org/gitlab'}) RETURN p.id, p.full_path LIMIT 1. orbit.dsl serves the language and orbit.schema the entities, properties and relationship types it accepts"

// queryObjectRefusal is the refusal GitLab answers a query written as a JSON
// object with, sent as text: the Knowledge Graph parses it as GQL and answers
// compile_error, "schema violation: Orbit query syntax at line 1, column 1:
// expected Statement" (measured 2026-10-17 and again 2026-10-29). compile_error
// alone would not do: a GQL query refused for what it asked carries that code
// too, and would be told to send GQL when it was GQL.
const queryObjectRefusal = "Orbit query syntax"

// queryRefusalCodes are the codes POST /orbit/query refuses a request itself
// with (doc/api/orbit.md), since the route moved from Workhorse to Rails: the
// query did not compile or validate, or the request was otherwise invalid.
// GitLab answers each as {"code":"...","message":"..."}, which GitLab's own
// error shape ({message}) is not, so the message is read by [queryRefusal]
// here or it is withheld.
var queryRefusalCodes = map[string]bool{"invalid_request": true, "compile_error": true, "validation_error": true}

// queryRefusal renders GitLab's {code, message} refusal of a query, bounded,
// or "" when err is not one. It shares [orbitCodeMessageRefusal] with the
// named query's refusal, which answers the same shape.
func queryRefusal(err error) string {
	return orbitCodeMessageRefusal(err, queryRefusalCodes)
}

// wrapQueryErr classifies a failed [Query] on POST /orbit/query, the Rails
// route the query moved to. A 400 is a query GitLab refused to run: one written
// as a JSON object and refused for its language is answered by
// [queryObjectRefusedHint], and any other by [queryRefusedHint]; GitLab's own
// account of the fault reaches the caller in the wrapped error either way,
// since its {code, message} body is rendered there. A 422 whose body is a
// validation_error is a query fault too, not the billing-group refusal, so it
// is pointed at the query rather than at [wrapUnprocessable]'s billing hint.
// Every other status, 402, 502 and 504 among them, is classified the way every
// Orbit failure is, by [wrapOrbitErr].
func wrapQueryErr(err error, query string) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		if writtenAsObject(query) && toolutil.ContainsAny(err, queryObjectRefusal) {
			return toolutil.WrapErrWithHint(orbitQueryOp, err, queryObjectRefusedHint)
		}
		return toolutil.WrapErrWithHint(orbitQueryOp, err, queryRefusedHint)
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) && queryRefusal(err) != "":
		return toolutil.WrapErrWithHint(orbitQueryOp, err, queryRefusedHint)
	default:
		return wrapOrbitErr(orbitQueryOp, err)
	}
}

// writtenAsObject reports whether a query is text that opens a JSON object,
// which a client that serializes a nested object sends in place of the
// object, and a caller still writing the JSON query DSL sends as its query. No
// GQL statement opens with a brace, since one starts with MATCH or CALL.
func writtenAsObject(query string) bool {
	return strings.HasPrefix(strings.TrimSpace(query), "{")
}

// schemaResponseFormat normalizes the SchemaInput format fields. The
// input accepts both Format and ResponseFormat; each is normalized on its
// own, so "json" and "raw" agree, and the two must then name the same format
// when both are set. Nil means neither was set.
func schemaResponseFormat(input SchemaInput) (*gl.OrbitResponseFormatValue, error) {
	format, _, err := responseFormat(input.Format, "format")
	if err != nil {
		return nil, err
	}
	alias, _, err := responseFormat(input.ResponseFormat, "response_format")
	if err != nil {
		return nil, err
	}
	if format == nil {
		return alias, nil
	}
	if alias != nil && *alias != *format {
		return nil, errors.New("format and response_format must match when both are set")
	}
	return format, nil
}

// responseFormat normalizes a user-supplied format string to the value
// GitLab accepts. Returns (nil, false, nil) when the input is empty, and
// refuses what [contentFormats] does not hold before a request is made.
func responseFormat(format, field string) (*gl.OrbitResponseFormatValue, bool, error) {
	normalized := normalizedFormat(format)
	if normalized == "" {
		return nil, false, nil
	}
	if !slices.Contains(contentFormats, normalized) {
		return nil, false, errors.New("invalid " + field + ": use raw or llm")
	}
	return sentFormat(normalized), true, nil
}

// normalizedFormat is a format as the published lists spell it.
func normalizedFormat(format string) string {
	return strings.ToLower(strings.TrimSpace(format))
}

// sentFormat is the name GitLab has for a published format: its own, but for
// [jsonFormatSynonym].
func sentFormat(published string) *gl.OrbitResponseFormatValue {
	value := gl.OrbitResponseFormatValue(published)
	if published == jsonFormatSynonym {
		value = gl.OrbitResponseFormatRaw
	}
	return &value
}

// jsonFormatSynonym is the one response format this server accepts that
// GitLab does not. It is sent as raw rather than refused, because it was
// offered here as a value until GitLab's refusal of it was measured and a
// caller may still send it.
const jsonFormatSynonym = "json"

// responseFormatName returns the string form of a format pointer, or
// "" when the pointer is nil.
func responseFormatName(format *gl.OrbitResponseFormatValue) string {
	if format == nil {
		return ""
	}
	return string(*format)
}

// orbitUnavailableHint follows an Orbit answer that is a refusal or that
// carries nothing. It is answered on GitLab.com, the one instance class this
// server offers these actions on (see [ActionSpecs]), where GitLab since its
// general availability serves Orbit only for a top-level group that holds
// Orbit access.
const orbitUnavailableHint = "GitLab.com serves Orbit only to a token that can read a top-level group with Orbit access and Orbit turned on; check the group's Orbit settings and access"

// wrapOrbitErr classifies an HTTP error from the Orbit API and
// attaches a domain-specific actionable hint. A 404 and a permission refusal
// get the availability hint, since GitLab answers both to a user or namespace
// Orbit does not serve (403 "No Orbit enabled namespaces available" since
// Orbit's general availability). The hint names an access gate, so the
// refusal is read with [toolutil.IsPermissionRefusal] rather than by its
// status: a 403 refusing the account itself, as a blocked user's is, says
// nothing about Orbit. 402 names exhausted billing credits; 400 hints at the
// query/format/scope parameters; a 422 asks for the group Orbit bills
// ([wrapUnprocessable]); 429 and 503 hint at backoff; 502 and 504, which the
// query route began to answer when it moved from Workhorse to Rails, hint that
// Orbit did not answer in time; everything else uses the generic wrap.
func wrapOrbitErr(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, orbitUnavailableHint)
	}
	if toolutil.IsHTTPStatus(err, http.StatusPaymentRequired) {
		return toolutil.WrapErrWithHint(op, err,
			"Orbit billing credits are exhausted for the namespace; top up the group's Orbit credits or wait for the trial to renew")
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) {
		return toolutil.WrapErrWithHint(op, err,
			"check the Orbit query, response_format, and graph_status scope parameters")
	}
	if toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) {
		return wrapUnprocessable(op, err)
	}
	if toolutil.IsHTTPStatus(err, http.StatusTooManyRequests) {
		return toolutil.WrapErrWithHint(op, err,
			"Orbit request was rate-limited; retry later with a smaller query or lower request volume")
	}
	if toolutil.IsHTTPStatus(err, http.StatusServiceUnavailable) {
		return toolutil.WrapErrWithHint(op, err,
			"Orbit service is temporarily unavailable; retry later")
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadGateway) || toolutil.IsHTTPStatus(err, http.StatusGatewayTimeout) {
		return toolutil.WrapErrWithHint(op, err,
			"Orbit did not answer in time; retry later, with a smaller query if the statement was large")
	}
	return toolutil.WrapErr(op, err)
}

// orbitCodeMessageRefusal renders GitLab's {code, message} refusal of a POST
// Orbit route, bounded, or "" when err is not one or the code is not in codes.
// internal/toolutil reflects only GitLab's own {message} error shape, so this
// two-key {code, message} shape, which the query and the named-query routes
// answer a refused request with, is read here or the message is withheld. It
// is read only in exactly that shape: the two keys, a string code the caller
// named as refusable, and a string message, GitLab's account of what to fix.
func orbitCodeMessageRefusal(err error, codes map[string]bool) string {
	var glErr *gl.ErrorResponse
	if !errors.As(err, &glErr) {
		return ""
	}
	// An empty body does not decode either, so it needs no check of its own.
	var body map[string]json.RawMessage
	if json.Unmarshal(glErr.Body, &body) != nil || len(body) != 2 {
		return ""
	}
	var code string
	var message *string
	if json.Unmarshal(body["code"], &code) != nil || json.Unmarshal(body["message"], &message) != nil {
		return ""
	}
	if !codes[code] || message == nil {
		return ""
	}
	return toolutil.BoundedGitLabMessage(code + ": " + *message)
}

// convertQuery projects a GitLab SDK [gl.OrbitQueryResult] into the
// MCP-tool [QueryOutput], decoding the raw JSON result envelope so
// downstream formatters can pretty-print it.
func convertQuery(result *gl.OrbitQueryResult) QueryOutput {
	if result == nil {
		return QueryOutput{}
	}
	return QueryOutput{
		Result:          decodeRaw(result.Result),
		QueryType:       result.QueryType,
		RawQueryStrings: result.RawQueryStrings,
		// A raw query's count is published through a pointer, zero included,
		// while a formatted answer that carries no count leaves RowCount nil,
		// which omitempty omits rather than publishing a fabricated zero.
		RowCount: new(result.RowCount),
	}
}

// decodeRaw parses a [json.RawMessage] into a generic value, falling
// back to the raw bytes (as a string) when the payload is not valid
// JSON. Returns nil for empty input so callers can treat absent
// payloads as zero values.
func decodeRaw(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	return value
}
