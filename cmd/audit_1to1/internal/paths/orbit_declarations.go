// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"sort"
)

// orbitDeclaration records why a disagreement between an Orbit output type and
// its recorded answers is not a defect.
//
// It is [shapeDeclaration]'s counterpart for the Orbit record, kept in a table
// of its own because its findings are keyed by where they sit in the answer
// rather than by the type declaring them: StatusComponent is published both at
// the top of the status output, where GitLab never sends it, and under system,
// where it does, and one declaration keyed on the type would excuse both.
//
// The bar is the one every declaration table here holds: the handler in
// GitLab's source that builds the answer, the code in the Orbit service or in
// Workhorse that decides the key, or, for a field this server fills itself,
// the code here that fills it. A declaration that matches no finding is
// reported stale, so the excuse cannot outlive the thing it excused.
type orbitDeclaration struct {
	// Package owns the output type, repository relative.
	Package string
	// Output is the type the recorded calls returned.
	Output string
	// Path is where the field sits under the output, element markers elided,
	// except for a kind recorded on the elements of a list, whose path ends in
	// one marker per depth, the way the finding spells it.
	Path string
	// Direction is the question the finding answers.
	Direction orbitDirection
	// Category says what kind of disagreement this is.
	Category string
	// Reason says why, in the words a reviewer needs to judge whether it still
	// holds.
	Reason string
}

// orbitDirection names the question an Orbit finding answers, and so which
// list of the report it sits in.
type orbitDirection string

const (
	// orbitPublished is a field a type publishes that no recorded answer
	// carries.
	orbitPublished orbitDirection = "published"
	// orbitSent is a key a recorded answer carries that no field publishes.
	orbitSent orbitDirection = "sent"
	// orbitKind is a kind a recorded answer carries at a field that the
	// published field's Go type does not carry as it came.
	orbitKind orbitDirection = "kind"
	// orbitDecoderKind is a kind a recorded answer carries at a field of the
	// client-go struct the handler decodes it into, that the struct's Go type
	// does not decode.
	orbitDecoderKind orbitDirection = "decoder-kind"
)

// Orbit declaration categories. The category for a key client-go promoted to
// where GitLab never sent it retired with GET /orbit/status, whose flat shape
// client-go's OrbitStatus promoted; the status is read from GraphQL since
// 2026-10-29.
const (
	// categoryOrbitConditional is a key GitLab sends only under a condition the
	// recording did not meet and could not, from the Orbit service's or
	// GitLab's own code.
	categoryOrbitConditional = "sent-only-under-a-condition-the-recording-did-not-meet"
	// categoryOrbitWholeBody is a field that carries a body GitLab sends
	// without keys of its own: a verbatim document, or text.
	categoryOrbitWholeBody = "this-server-carries-a-body-gitlab-sends-without-keys"
	// categoryOrbitInputNotAsked is a key GitLab sends only for an input the
	// recording does not make, from GitLab's own code: a reference that
	// resolves to another kind of object than the one the recording asks
	// about, an expansion it does not ask for, a token that resolves nothing,
	// or a hit of a kind the fixture namespace's search does not find. The
	// recording asks each action one question, so the keys of the others are
	// declared rather than recorded.
	categoryOrbitInputNotAsked = "sent-for-an-input-the-recording-does-not-make"
)

// orbitPkg is the package every Orbit declaration is about.
const orbitPkg = toolsDir + "/orbit"

// reasonToolText answers the llm text of an Orbit MCP command.
const reasonToolText = "the llm format of an Orbit MCP command is the text block of the tools/call result (ee/lib/api/orbit/mcp.rb " +
	"dispatches tools/call to the command, whose llm answer is TOON text), recorded at result.content[].text as text with no keys. " +
	"The handler (callMCPTool in internal/tools/orbit/mcp.go) publishes the text as formatted_text, the name the other Orbit answers give their llm text."

// reasonEndpointNames answers the pair of node kinds of a schema edge.
const reasonEndpointNames = "GitLab's GraphQL OrbitSchemaEdgeEndpoint answers each end of an edge as an OrbitSchemaNode, of which querySchema " +
	"(internal/tools/orbit/graphql.go) asks the name alone, as source { name } and target { name }; convertSchema publishes the two names " +
	"as source_type and target_type, the names SchemaEdgeVariant has carried since the REST schema route answered them flat."

// reasonInputSchema answers the input schema of an Orbit MCP tool.
const reasonInputSchema = "MCP's tools/list answers each tool's input JSON Schema as inputSchema, the key the MCP specification names; Tools " +
	"(internal/tools/orbit/mcp.go) publishes it as parameters, the name the REST manifest GET /orbit/tools gave it until " +
	"gitlab-org/gitlab!265998 removed the route, so the output keeps its field."

// formatEcho answers the response format an Orbit handler echoes beside a
// structured answer, which GitLab does not send.
func formatEcho(handler, file string) string {
	return "the response format the caller asked for, echoed by " + handler + " (internal/tools/orbit/" + file + ") through " +
		"responseFormatName so a reader can tell the structured answer from the compact llm text; GitLab answers with the " +
		"result alone, in whichever format was asked."
}

// restText answers the llm text of an Orbit REST route.
func restText(route, handler, file string) string {
	return "the llm answer to " + route + " is text/plain, so it has no keys at all; " + handler + " (internal/tools/orbit/" + file +
		") reads it into a buffer and publishes it as formatted_text, the name the other Orbit answers give their llm text."
}

// contextServiceSource is where GitLab builds what orbit.context answers.
const contextServiceSource = "ee/app/services/analytics/orbit/context_service.rb at v19.6.1-ee"

// reasonExpansionNotAsked opens the reason of every key of a context's
// expansion: GitLab writes none of them for a call that does not expand, and
// the recording does not.
const reasonExpansionNotAsked = "ContextService#expansion (" + contextServiceSource + ") answers nil unless the call sets expand, " +
	"and the recorded calls do not; "

// jobAndPipelineSummaries names the two summary builders that write the
// keys a job and a pipeline share.
const jobAndPipelineSummaries = "job_summary and pipeline_summary"

// contextSummaryBuilders names, for every summary key the recorded context of
// the fixture issue does not carry, the summary builders of
// [contextServiceSource] that write it. ContextService#summary picks one
// builder by the type the token resolves to, and work_item_summary for a work
// item, which is what the recording asks about.
var contextSummaryBuilders = map[string]string{
	"allow_failure":        "job_summary",
	"author":               "merge_request_summary",
	"author_name":          "commit_summary",
	"authored_date":        "commit_summary",
	"changed_files":        "merge_request_summary and commit_summary",
	"default_branch":       "branch_summary",
	"failed_jobs":          "merge_request_summary, pipeline_summary and branch_summary",
	"failed_tests":         "job_summary, through the JobFailure it merges",
	"failure_reason":       "job_summary",
	"head_pipeline_status": "merge_request_summary",
	"id":                   jobAndPipelineSummaries,
	"jobs":                 "pipeline_summary",
	"linked_issues":        "merge_request_summary",
	"log":                  "job_summary, through the JobFailure it merges",
	"merge_commit_sha":     "merge_request_summary",
	"merge_request":        "job_summary, pipeline_summary and branch_summary",
	"merge_requests":       "commit_summary",
	"name":                 "job_summary and branch_summary",
	"pipeline_id":          "job_summary, branch_summary and commit_summary",
	"pipeline_status":      "job_summary, branch_summary and commit_summary",
	"ref":                  jobAndPipelineSummaries,
	"reviewers":            "merge_request_summary",
	"sha":                  "job_summary, pipeline_summary, branch_summary and commit_summary",
	"source":               "pipeline_summary",
	"source_branch":        "merge_request_summary",
	"stage":                "job_summary",
	"status":               jobAndPipelineSummaries,
	"target_branch":        "merge_request_summary",
}

// contextSummaryDeclarations declares every summary key of
// [contextSummaryBuilders], in key order.
func contextSummaryDeclarations() []orbitDeclaration {
	keys := make([]string, 0, len(contextSummaryBuilders))
	for key := range contextSummaryBuilders {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	declarations := make([]orbitDeclaration, 0, len(keys))
	for _, key := range keys {
		declarations = append(declarations, orbitDeclaration{
			Package: orbitPkg, Output: "EntityContextOutput", Path: "entities.summary." + key, Direction: orbitPublished,
			Category: categoryOrbitInputNotAsked,
			Reason: "ContextService#summary (" + contextServiceSource + ") writes a summary by the type the token resolves to, and " +
				key + " only in " + contextSummaryBuilders[key] + ". The recorded context calls ask about the fixture issue, a work " +
				"item, whose summary work_item_summary writes without it; ContextSummary publishes the union of every builder's keys.",
		})
	}
	return declarations
}

// grepServiceSource is where GitLab builds what orbit.grep answers.
const grepServiceSource = "ee/app/services/analytics/orbit/grep_service.rb at v19.6.1-ee"

// grepReferenceKeys names, for every reference key the recorded search of the
// fixture namespace does not carry, the scope whose hits GrepService's
// reference_for writes it for.
var grepReferenceKeys = map[string]string{
	"name":               "a branch (the branches scope, searched only when asked for)",
	"namespace_path":     "a work item of a group rather than of a project (work_item_reference)",
	"noteable":           "a note (the notes scope), when the note is on a work item or merge request",
	"noteable_reference": "a note (the notes scope)",
	"sha":                "a commit (the commits scope)",
}

// grepReferenceDeclarations declares every reference key of
// [grepReferenceKeys], in key order.
func grepReferenceDeclarations() []orbitDeclaration {
	keys := make([]string, 0, len(grepReferenceKeys))
	for key := range grepReferenceKeys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	declarations := make([]orbitDeclaration, 0, len(keys))
	for _, key := range keys {
		declarations = append(declarations, orbitDeclaration{
			Package: orbitPkg, Output: "GrepOutput", Path: "results.reference." + key, Direction: orbitPublished,
			Category: categoryOrbitInputNotAsked,
			Reason: "GrepService#reference_for (" + grepServiceSource + ") writes a hit's reference by the scope that found it, and " +
				key + " only for " + grepReferenceKeys[key] + ". The recorded search of the fixture namespace found work items, " +
				"merge requests and files, whose references carry other keys; GrepReference publishes the union of every scope's.",
		})
	}
	return declarations
}

// reasonCommandsWrapped answers the bare list orbit.command_list reads.
const reasonCommandsWrapped = "list_commands of the Orbit MCP endpoint answers a bare JSON array of commands, each with name, description " +
	"and parameters; CommandList (internal/tools/orbit/commands.go) publishes the array as commands, each command with the " +
	"action of this server that runs it (performed_by), beside the format it read, so the keys GitLab sends at the top of the " +
	"array sit one level down in the output. The audit unwraps a bare array only for an output with one field."

// declaredOrbitFields holds every Orbit finding that is not a defect, each
// with the evidence that settles it.
var declaredOrbitFields = slices.Concat(declaredOrbitReads, contextSummaryDeclarations(), grepReferenceDeclarations())

// declaredOrbitReads holds the declarations written out one by one.
var declaredOrbitReads = []orbitDeclaration{
	{Package: orbitPkg, Output: "CommandListOutput", Path: "commands", Direction: orbitPublished, Category: categoryServerDerived, Reason: reasonCommandsWrapped},
	{Package: orbitPkg, Output: "CommandListOutput", Path: "name", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonCommandsWrapped},
	{Package: orbitPkg, Output: "CommandListOutput", Path: "description", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonCommandsWrapped},
	{Package: orbitPkg, Output: "CommandListOutput", Path: "parameters", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonCommandsWrapped},
	{Package: orbitPkg, Output: "CommandListOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: reasonToolText},
	{Package: orbitPkg, Output: "CommandListOutput", Path: "response_format", Direction: orbitPublished, Category: categoryServerDerived, Reason: formatEcho("CommandList", "commands.go")},
	{Package: orbitPkg, Output: "QueryResponseFormatOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: reasonToolText},
	{Package: orbitPkg, Output: "QueryResponseFormatOutput", Path: "response_format", Direction: orbitPublished, Category: categoryServerDerived, Reason: formatEcho("QueryResponseFormat", "commands.go")},
	{Package: orbitPkg, Output: "EntityContextOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: restText("POST /orbit/context", "EntityContext", "entity_context.go")},
	{Package: orbitPkg, Output: "EntityContextOutput", Path: "response_format", Direction: orbitPublished, Category: categoryServerDerived, Reason: formatEcho("EntityContext", "entity_context.go")},
	{
		Package: orbitPkg, Output: "EntityContextOutput", Path: "entities.error", Direction: orbitPublished, Category: categoryOrbitInputNotAsked,
		Reason: "ContextService#unfound (" + contextServiceSource + ") answers error: { code } only for a token that resolves to nothing " +
			"the caller may read, with found false; the recorded calls ask about the fixture issue, which resolves.",
	},
	{
		Package: orbitPkg, Output: "EntityContextOutput", Path: "entities.expansion.error", Direction: orbitPublished, Category: categoryOrbitInputNotAsked,
		Reason: reasonExpansionNotAsked +
			"ContextExpansionService (context_expansion_service.rb at the same tag) answers error: { code } when the type has " +
			"no expansion query, the object is outside the graph or GitLab's query fails.",
	},
	{
		Package: orbitPkg, Output: "EntityContextOutput", Path: "entities.expansion.query", Direction: orbitPublished, Category: categoryOrbitInputNotAsked,
		Reason: reasonExpansionNotAsked +
			"ContextExpansionService#outcome (context_expansion_service.rb at the same tag) echoes the named query it ran as query.",
	},
	{
		Package: orbitPkg, Output: "EntityContextOutput", Path: "entities.expansion.result", Direction: orbitPublished, Category: categoryOrbitInputNotAsked,
		Reason: reasonExpansionNotAsked +
			"ContextExpansionService (context_expansion_service.rb at the same tag) answers the graph query's body as result.",
	},
	{Package: orbitPkg, Output: "GrepOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: restText("GET /orbit/grep", "Grep", "grep.go")},
	{Package: orbitPkg, Output: "GrepOutput", Path: "response_format", Direction: orbitPublished, Category: categoryServerDerived, Reason: formatEcho("Grep", "grep.go")},
	{
		Package: orbitPkg, Output: "GrepOutput", Path: "scopes.reason", Direction: orbitPublished, Category: categoryOrbitInputNotAsked,
		Reason: "GrepService (" + grepServiceSource + ") answers reason: { code } only for a scope it did not search: skipped once the " +
			"limit is reached, unavailable for the target or the search type, or failed. Every scope of the recorded search of the " +
			"fixture namespace was searched, status ok, which carries backend, result_count and pagination instead.",
	},
	{
		Package: orbitPkg, Output: "SkillFileOutput", Path: "content", Direction: orbitPublished, Category: categoryOrbitWholeBody,
		Reason: "GET /orbit/skills/:name/*path answers the file itself, text/markdown for SKILL.md, so it has no keys at all; SkillFile " +
			"(internal/tools/orbit/skills.go) reads the body into a buffer and publishes it as content.",
	},
	{
		Package: orbitPkg, Output: "SkillFileOutput", Path: "content_type", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "the Content-Type header GitLab answered the skill file with, which SkillFile (internal/tools/orbit/skills.go) publishes " +
			"beside the body, since the body of GET /orbit/skills/:name/*path is the file and carries no keys.",
	},
	{
		Package: orbitPkg, Output: "SkillFileOutput", Path: "name", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "the skill name the caller asked for, as SkillFile (internal/tools/orbit/skills.go) validated it, echoed beside the file, " +
			"whose body (the file itself) names neither the skill nor the path.",
	},
	{
		Package: orbitPkg, Output: "SkillFileOutput", Path: "path", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "the file path the caller asked for, as SkillFile (internal/tools/orbit/skills.go) trimmed and validated it, echoed beside " +
			"the file, whose body (the file itself) names neither the skill nor the path.",
	},
	{
		Package: orbitPkg, Output: "SkillGetOutput", Path: "files.size", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "GET /orbit/skills/:name answers every file of the skill with its whole content; SkillGet (internal/tools/orbit/skills.go) " +
			"publishes each file's path, digest and length in bytes instead, so a model reads the list without paying for every file " +
			"and asks orbit.skill_file for the one it needs.",
	},
	{
		Package: orbitPkg, Output: "SkillGetOutput", Path: "files.content", Direction: orbitSent, Category: categoryServerDerived,
		Reason: "GET /orbit/skills/:name answers every file of the skill with its whole content; SkillGet (internal/tools/orbit/skills.go) " +
			"publishes each file's path, digest and length in bytes instead, so a model reads the list without paying for every file " +
			"and asks orbit.skill_file for the one it needs.",
	},
	{Package: orbitPkg, Output: "DSLOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: reasonToolText},
	{Package: orbitPkg, Output: "SchemaOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody, Reason: reasonToolText},
	{
		Package: orbitPkg, Output: "SchemaOutput", Path: "domains", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "GitLab's GraphQL OrbitSchema lists no domains, and each OrbitSchemaNode names its domain (domain { name }); convertSchema " +
			"(internal/tools/orbit/graphql.go) groups the node names under each domain in the order GitLab lists the nodes, which is the " +
			"list the REST schema route answered as domains[].node_names until gitlab-org/gitlab!265633 removed it.",
	},
	{Package: orbitPkg, Output: "SchemaOutput", Path: "edges.variants.source_type", Direction: orbitPublished, Category: categoryServerDerived, Reason: reasonEndpointNames},
	{Package: orbitPkg, Output: "SchemaOutput", Path: "edges.variants.target_type", Direction: orbitPublished, Category: categoryServerDerived, Reason: reasonEndpointNames},
	{Package: orbitPkg, Output: "SchemaOutput", Path: "edges.variants.source", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonEndpointNames},
	{Package: orbitPkg, Output: "SchemaOutput", Path: "edges.variants.target", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonEndpointNames},
	{
		Package: orbitPkg, Output: "SchemaOutput", Path: "nodes.domain", Direction: orbitKind, Category: categoryServerDerived,
		Reason: "GitLab's GraphQL OrbitSchemaNode.domain is an OrbitSchemaDomain object whose one field is its name; convertSchema " +
			"(internal/tools/orbit/graphql.go) publishes the name as the string SchemaNode.domain.",
	},
	{Package: orbitPkg, Output: "ToolsOutput", Path: "tools.parameters", Direction: orbitPublished, Category: categoryServerDerived, Reason: reasonInputSchema},
	{Package: orbitPkg, Output: "ToolsOutput", Path: "tools.inputSchema", Direction: orbitSent, Category: categoryServerDerived, Reason: reasonInputSchema},
	{
		Package: orbitPkg, Output: "QueryOutput", Path: "raw_query_strings", Direction: orbitPublished, Category: categoryOrbitConditional,
		Reason: "workhorse/internal/orbit/sendquery.go writes the query answer as queryResponse, whose RawQueryStrings is " +
			"`json:\"raw_query_strings,omitempty\"`, and the Knowledge Graph service fills it only when the query sets " +
			"options.include_debug_sql and the caller may see debug SQL (crates/query-engine/shared/src/stages/output.rs in " +
			"gitlab-org/orbit/knowledge-graph, `requested && can_see_debug_sql(ctx)`). The recorded query asks for no debug SQL.",
	},
	{
		Package: orbitPkg, Output: "QueryOutput", Path: "formatted_text", Direction: orbitPublished, Category: categoryOrbitWholeBody,
		Reason: "the llm and gql answers to POST /orbit/query are text/plain, both written by writeLLMResultResponse in " +
			"workhorse/internal/orbit/sendquery.go, so they have no keys at all. Query reads either through client-go's QueryRaw and " +
			"publishes the text as formatted_text, the name the other Orbit answers give their llm text.",
	},
	{
		Package: orbitPkg, Output: "DSLOutput", Path: "response_format", Direction: orbitPublished, Category: categoryServerDerived,
		Reason: "the response format the caller asked for, echoed by DSL (internal/tools/orbit/mcp.go) so a reader can " +
			"tell the query command read as JSON from its compact llm text; list_commands of the Orbit MCP endpoint answers " +
			"with the commands alone.",
	},
}

// declaredOrbitField finds the declaration covering one finding.
func declaredOrbitField(finding OrbitField, direction orbitDirection) (orbitDeclaration, bool) {
	for _, declaration := range declaredOrbitFields {
		if declaration.covers(finding, direction) {
			return declaration, true
		}
	}
	return orbitDeclaration{}, false
}

// covers reports whether this declaration accounts for one finding.
func (d orbitDeclaration) covers(finding OrbitField, direction orbitDirection) bool {
	return d.Package == finding.Package && d.Output == finding.Output && d.Path == finding.Path && d.Direction == direction
}

// key names one declaration in a report.
func (d orbitDeclaration) key() string {
	return d.Package + "." + d.Output + " " + d.Path + " (" + string(d.Direction) + ")"
}

// classified returns the check with the declaration that accounts for each
// finding of the three questions, both halves of the third, attached, and the
// declarations that accounted for none named, sorted and nil when there are
// none. The fields whose type could not be judged are no finding, so nothing
// declares them.
func (c OrbitCheck) classified() OrbitCheck {
	used := map[string]bool{}
	c.Unpublished = classifyOrbitDirection(c.Unpublished, orbitPublished, used)
	c.Unsurfaced = classifyOrbitDirection(c.Unsurfaced, orbitSent, used)
	c.Mismatched = classifyOrbitDirection(c.Mismatched, orbitKind, used)
	c.DecoderMismatched = classifyOrbitDirection(c.DecoderMismatched, orbitDecoderKind, used)
	c.UnusedDeclarations = nil
	for _, declaration := range declaredOrbitFields {
		if !used[declaration.key()] {
			c.UnusedDeclarations = append(c.UnusedDeclarations, declaration.key())
		}
	}
	sort.Strings(c.UnusedDeclarations)
	return c
}

// classifyOrbitDirection annotates one direction's findings, recording in used
// the declarations that accounted for something.
func classifyOrbitDirection(found []OrbitField, direction orbitDirection, used map[string]bool) []OrbitField {
	var classified []OrbitField
	for _, finding := range found {
		if declaration, ok := declaredOrbitField(finding, direction); ok {
			finding.Category = declaration.Category
			finding.Reason = declaration.Reason
			used[declaration.key()] = true
		}
		classified = append(classified, finding)
	}
	return classified
}
