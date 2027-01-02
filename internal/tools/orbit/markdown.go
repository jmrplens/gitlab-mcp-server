// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hintGraphStatus is the next step the status card ends on, whichever of its
// two shapes it takes: cluster health says nothing about one namespace.
const hintGraphStatus = "inspect indexing status for a namespace or project"

// orbitNotFoundOutput is returned by MCP Orbit tools when the requested resource or feature is not found (HTTP 404).
// Used to provide actionable hints for missing Orbit endpoints or disabled features.
// Hints are the next steps of a route whose 404 is about what the caller named, such
// as one skill; without them the result names what Orbit needs to be served at all.
type orbitNotFoundOutput struct {
	Resource   string
	Identifier string
	Hints      []string
}

// init registers all Markdown formatters for Orbit MCP tool outputs.
//
// Each formatter converts a tool output struct into a Markdown summary
// suitable for both LLM and user-facing documentation. The formatter
// for [orbitNotFoundOutput] produces the standard 404 guidance.
func init() {
	toolutil.RegisterMarkdownResult(formatOrbitNotFound)
	toolutil.RegisterMarkdown[StatusOutput](FormatStatusMarkdown)
	toolutil.RegisterMarkdown[SchemaOutput](FormatSchemaMarkdown)
	toolutil.RegisterMarkdown[ToolsOutput](FormatToolsMarkdown)
	toolutil.RegisterMarkdown[DSLOutput](FormatDSLMarkdown)
	toolutil.RegisterMarkdown[QueryOutput](FormatQueryMarkdown)
	toolutil.RegisterMarkdown[GraphStatusOutput](FormatGraphStatusMarkdown)
	toolutil.RegisterMarkdown[QueryTemplatesOutput](FormatQueryTemplatesMarkdown)
	toolutil.RegisterMarkdown[QueryResponseFormatOutput](FormatQueryResponseFormatMarkdown)
	toolutil.RegisterMarkdown[CommandListOutput](FormatCommandListMarkdown)
	toolutil.RegisterMarkdown[SkillListOutput](FormatSkillListMarkdown)
	toolutil.RegisterMarkdown[SkillGetOutput](FormatSkillGetMarkdown)
	toolutil.RegisterMarkdown[SkillFileOutput](FormatSkillFileMarkdown)
	toolutil.RegisterMarkdown[EntityContextOutput](FormatEntityContextMarkdown)
	toolutil.RegisterMarkdown[GrepOutput](FormatGrepMarkdown)
	toolutil.RegisterMarkdown[UpdateOutput](FormatUpdateMarkdown)
	toolutil.RegisterMarkdown[StartTrialOutput](FormatStartTrialMarkdown)
	toolutil.RegisterMarkdown[InstanceStartTrialOutput](FormatInstanceStartTrialMarkdown)
	toolutil.RegisterMarkdown[ExcludeGroupOutput](FormatExcludeGroupMarkdown)
	toolutil.RegisterMarkdown[UnexcludeGroupOutput](FormatUnexcludeGroupMarkdown)
	toolutil.RegisterMarkdown[UpdateSettingsOutput](FormatUpdateSettingsMarkdown)
}

// FormatGrepMarkdown renders what a search found as the card of one object:
// the target and how many hits came back, the hits as a table with the token
// each carries and the state of a work item or merge request, every file's matching passages in a fence sized to them, and
// the scopes GitLab did not search with the reason. The llm text is the whole
// body.
func FormatGrepMarkdown(out GrepOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Grep")
	contextHint := toolutil.HintAction(orbitActionContext, "read a work item's, merge request's, commit's or branch's summary by the token a hit carries")
	queryHint := toolutil.HintAction(orbitActionQuery, "query the graph from a hit's id")
	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(contextHint, queryHint)
		return b.String()
	}
	if out.Target != nil {
		c.Code("Target", out.Target.Token)
		c.Field("Path", out.Target.FullPath)
	}
	c.Int("Results", int64(out.ResultCount))
	if out.Truncated {
		c.Note("GitLab ended the search at the limit, or a scope held more than per_scope.")
	}
	if len(out.Results) > 0 {
		table := c.Table("Results", "Scope", "Type", "Token", "Where", "State", "Text")
		for _, result := range out.Results {
			token := ""
			if result.Token != nil {
				token = toolutil.MdCodeSpanCell(*result.Token)
			}
			table.Row(
				toolutil.EscapeMdTableCell(result.Scope),
				toolutil.EscapeMdTableCell(result.Type),
				token,
				toolutil.EscapeMdTableCell(grepWhere(result.Reference)),
				toolutil.EscapeMdTableCell(result.State),
				toolutil.EscapeMdTableCell(result.Text),
			)
		}
	}
	writeSkippedScopes(c, out.Scopes)
	for _, result := range out.Results {
		for _, match := range result.Matches {
			c.Fence(fmt.Sprintf("%s:%d-%d", result.Reference.Path, match.StartLine, match.EndLine), "text", match.Text)
		}
	}
	c.End(contextHint, queryHint)
	return b.String()
}

// writeSkippedScopes writes the scopes GitLab did not search, with why.
func writeSkippedScopes(c *toolutil.Card, scopes []GrepScope) {
	var skipped []GrepScope
	for _, scope := range scopes {
		if scope.Status != "ok" {
			skipped = append(skipped, scope)
		}
	}
	if len(skipped) == 0 {
		return
	}
	table := c.Table("Scopes not searched", "Scope", "Status", "Reason")
	for _, scope := range skipped {
		reason := ""
		if scope.Reason != nil {
			reason = scope.Reason.Code
		}
		table.Row(
			toolutil.EscapeMdTableCell(scope.Name),
			toolutil.EscapeMdTableCell(scope.Status),
			toolutil.EscapeMdTableCell(reason),
		)
	}
}

// grepWhere places a hit in one phrase: a file's path in its project, a
// work item's or merge request's project or group and iid, a commit's project
// and SHA, a branch's project, and what a note is on, as a reference and as
// the token orbit.context takes.
func grepWhere(ref GrepReference) string {
	iid := ""
	if ref.IID != 0 {
		iid = strconv.FormatInt(ref.IID, 10)
	}
	parts := make([]string, 0, 3)
	for _, part := range []string{
		cmp.Or(ref.ProjectPath, ref.NamespacePath), cmp.Or(ref.Path, iid, ref.SHA), ref.NoteableReference, ref.Noteable,
	} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}

// FormatEntityContextMarkdown renders what GitLab resolved a token to as the
// card of one object per entity: what it is, its summary's fields, its
// description quoted, its failed jobs with each log excerpt in a fence sized
// to it, and the named query its expansion ran with the graph answer, or the
// code GitLab answered for a token it resolved nothing for, with a next step
// that says what a not_found may mean. The llm text is the whole body.
func FormatEntityContextMarkdown(out EntityContextOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Context")
	namedHint := toolutil.HintAction(orbitActionNamedQuery, "read more of an entity's graph with context_for_issue, context_for_review or context_for_job and its id")
	var hints []string
	if slices.ContainsFunc(out.Entities, contextNotFound) || llmContextNotFound(out.FormattedText) {
		hints = append(hints, contextNotFoundHint)
	}
	hints = append(hints, namedHint)
	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(hints...)
		return b.String()
	}
	c.Field("Answer version", out.Version)
	for _, entity := range out.Entities {
		writeContextEntity(c, entity)
	}
	if len(out.Entities) == 0 {
		c.Note("GitLab resolved no entity.")
	}
	c.End(append(hints, toolutil.HintAction(orbitActionQuery, "query the graph from an entity's id"))...)
	return b.String()
}

// contextNotFoundHint is the next step of a token GitLab answered not_found.
// ContextService (ee/app/services/analytics/orbit/context_service.rb at
// v19.6.1-ee) says it of an object that does not exist, one the user cannot
// read and one the access token may not, alike, and a model that reads the code
// alone reports an object that exists as missing.
const contextNotFoundHint = "not_found does not say that the object does not exist: GitLab answers it for an object the user cannot read too, for one a fine-grained access token lacks the permission to read on the object's own project or group (read_orbit is not that permission), and, when the token is a classic one, for one whose top-level group enforces fine-grained tokens"

// contextNotFound reports whether GitLab answered an entity not_found.
func contextNotFound(entity ContextEntity) bool {
	return entity.Error != nil && entity.Error.Code == contextNotFoundCode
}

// llmContextNotFound reports whether GitLab's llm text answers its one entity
// not_found. ContextLlmFormatter (v19.6.1-ee) writes a header and then, for an
// entity it did not find, one line, `- "token" found=false error=code`. Only
// that second line is judged: below the line of an entity it found come the
// object's own texts, which may hold the same words.
func llmContextNotFound(text string) bool {
	_, rest, _ := strings.Cut(text, "\n")
	line, _, _ := strings.Cut(rest, "\n")
	return strings.HasPrefix(line, "- ") && strings.HasSuffix(line, " found=false error="+contextNotFoundCode)
}

// writeContextEntity writes one resolved entity as a section of the context
// card, titled by its resolved token, or by the token it was sent as when
// GitLab resolved nothing.
func writeContextEntity(c *toolutil.Card, entity ContextEntity) {
	title := entity.ResolvedToken
	if title == "" {
		title = entity.Token
	}
	section := c.Section(title)
	section.Code("Token", entity.Token)
	if !entity.Found {
		code := ""
		if entity.Error != nil {
			code = entity.Error.Code
		}
		section.Bool("Found", false)
		section.Code("Error", code)
		return
	}
	section.Field("Type", entity.Type)
	section.Code("ID", entity.ID)
	expansion := entity.Expansion
	if expansion != nil {
		writeExpansionRows(section, expansion)
	}
	if s := entity.Summary; s != nil {
		writeContextSummary(section, s)
		writeChangedFiles(section, s.ChangedFiles)
		writePipelineJobs(section, s.Jobs)
		writeFailedTests(section, s.FailedTests)
		writeFailedJobs(section, s.FailedJobs)
	}
	if expansion != nil && expansion.Result != nil {
		section.Fence("Expansion", "json", prettyAny(expansion.Result))
	}
}

// writeExpansionRows writes the named query an expansion ran or would have
// run, and why it answered no neighborhood when it did not, with the group
// GitLab asks the user to choose where that is the reason.
func writeExpansionRows(c *toolutil.Card, expansion *ContextExpansion) {
	if expansion.Query != nil {
		c.Code("Expansion query", expansion.Query.Name)
	}
	failed := expansion.Error
	if failed == nil {
		return
	}
	c.Code("Expansion error", failed.Code)
	c.Field("Expansion message", failed.Message)
	c.Link("Choose the group at", "", failed.DeepLink)
	groups := make([]string, 0, len(failed.Candidates))
	for _, candidate := range failed.Candidates {
		groups = append(groups, fmt.Sprintf("%s (%d)", candidate.Name, candidate.ID))
	}
	c.Field("Groups to choose from", strings.Join(groups, ", "))
}

// writeContextSummary writes the rows a summary fills, then its description
// quoted and a job's log excerpt fenced. Its lists are sections and tables,
// which [writeContextEntity] writes after every row.
func writeContextSummary(c *toolutil.Card, s *ContextSummary) {
	c.Field("Title", s.Title)
	c.Field("Name", s.Name)
	c.Field("State", s.State)
	c.Field("Status", s.Status)
	c.Field("Work item type", s.WorkItemType)
	if s.Author != nil {
		c.Field("Author", s.Author.Username)
	}
	c.Field("Commit author", s.AuthorName)
	c.Time("Authored", s.AuthoredDate)
	c.Field("Source branch", s.SourceBranch)
	c.Field("Target branch", s.TargetBranch)
	c.Field("Source", s.Source)
	c.Code("Ref", s.Ref)
	c.Code("SHA", s.SHA)
	c.Field("Head pipeline", s.HeadPipelineStatus)
	c.Field("Pipeline", s.PipelineStatus)
	c.Field("Labels", strings.Join(s.Labels, ", "))
	c.Field("Project", s.ProjectPath)
	c.Field("Cut by GitLab", strings.Join(s.Truncated, ", "))
	c.URL(s.WebURL)
	c.Text("Description", s.Description)
	c.Fence("Log", "text", s.Log)
}

// writeChangedFiles writes the files a merge request or a commit changes as a
// table, then each file's diff excerpt in a fence sized to it.
func writeChangedFiles(c *toolutil.Card, files []ContextChangedFile) {
	if len(files) == 0 {
		return
	}
	table := c.Table("Changed files", "Path", "Status", "Lines")
	for _, file := range files {
		path := toolutil.MdCodeSpanCell(file.Path)
		if file.OldPath != "" {
			path = toolutil.MdCodeSpanCell(file.OldPath) + " to " + path
		}
		table.Row(path, toolutil.EscapeMdTableCell(file.Status), toolutil.EscapeMdTableCell(strings.Join(file.Lines, ", ")))
	}
	for _, file := range files {
		c.Fence(file.Path, "diff", file.Diff)
	}
}

// writePipelineJobs writes a pipeline's jobs as a table.
func writePipelineJobs(c *toolutil.Card, jobs []ContextPipelineJob) {
	if len(jobs) == 0 {
		return
	}
	table := c.Table("Jobs", "Job", "Stage", "Status")
	for _, job := range jobs {
		table.Row(
			toolutil.MdTitleLink(job.Name, job.WebURL),
			toolutil.EscapeMdTableCell(job.Stage),
			toolutil.EscapeMdTableCell(job.Status),
		)
	}
}

// writeFailedTests writes a job's failed tests as a table, then the start of
// each test's output in a fence sized to it.
func writeFailedTests(c *toolutil.Card, tests []ContextFailedTest) {
	if len(tests) == 0 {
		return
	}
	table := c.Table("Failed tests", "Test", "Class", "File")
	for _, test := range tests {
		table.Row(
			toolutil.EscapeMdTableCell(test.Name),
			toolutil.EscapeMdTableCell(test.ClassName),
			toolutil.EscapeMdTableCell(test.File),
		)
	}
	for _, test := range tests {
		c.Fence(test.Name, "text", test.Output)
	}
}

// writeFailedJobs writes the failed jobs of a summary, one section each with
// its log excerpt in a fence sized to it and its failed tests.
func writeFailedJobs(c *toolutil.Card, jobs []ContextFailedJob) {
	for _, job := range jobs {
		section := c.Section("Failed job " + job.Name)
		section.Field("Stage", job.Stage)
		if job.FailureReason != nil {
			section.Field("Failure reason", *job.FailureReason)
		}
		section.Field("Cut by GitLab", strings.Join(job.Truncated, ", "))
		section.Fence("", "text", job.Log)
		writeFailedTests(section, job.FailedTests)
	}
}

// FormatQueryTemplatesMarkdown renders the query templates as the card of one
// object: how many there are, then each template as a section with its
// description and its GQL text in a fence sized to it, since the text is
// GitLab's and may hold anything. The text is the user's own, rendered with
// the user's id where a template asks about the user.
func FormatQueryTemplatesMarkdown(out QueryTemplatesOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Query Templates")
	queryHint := toolutil.HintAction(orbitActionQuery, "run a template's text as it is, or adapted, as a query")
	if len(out.Templates) == 0 {
		c.Note("GitLab rendered no query template for this user.")
		c.End(queryHint)
		return b.String()
	}
	c.Int("Templates", int64(len(out.Templates)))
	for _, template := range out.Templates {
		section := c.Section(template.Name)
		section.Text("Description", template.Description)
		section.Fence("", "cypher", template.Query)
	}
	c.End(queryHint, toolutil.HintAction(orbitActionDSL, "read the grammar the templates are written in"))
	return b.String()
}

// FormatQueryResponseFormatMarkdown renders the JSON Schema of a query's raw
// answer as the card of one object: its version and the schema in a fence
// sized to it, or the compact text GitLab answers the llm format with as the
// whole body.
func FormatQueryResponseFormatMarkdown(out QueryResponseFormatOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Response Format")
	queryHint := toolutil.HintAction(orbitActionQuery, "run a query whose raw answer this schema describes")
	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(queryHint)
		return b.String()
	}
	if out.Schema == nil && out.Version == "" {
		c.Note("GitLab described no response format.")
		c.End(queryHint)
		return b.String()
	}
	c.Field("Version", out.Version)
	if out.Schema != nil {
		c.Fence("JSON Schema", "json", prettyAny(out.Schema))
	}
	c.End(queryHint)
	return b.String()
}

// FormatCommandListMarkdown renders the command catalog of GitLab's Orbit MCP
// endpoint as a table of the commands and the action of this server that runs
// each, or the compact text GitLab answers the llm format with as the whole
// body. The input schemas stay in the structured output.
func FormatCommandListMarkdown(out CommandListOutput) string {
	var b strings.Builder
	if out.FormattedText != "" {
		c := toolutil.NewCard(&b, "Orbit Commands")
		c.Fence("", "text", out.FormattedText)
		c.End(toolutil.HintAction(orbitActionQuery, "run a graph query, the query_graph command"))
		return b.String()
	}
	if len(out.Commands) == 0 {
		return toolutil.EmptyMessage("Orbit commands")
	}
	toolutil.WriteListHeading(&b, "Orbit Commands", len(out.Commands), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Command", "Run by", "Description"))
	for _, command := range out.Commands {
		runBy := "none"
		if command.PerformedBy != "" {
			runBy = toolutil.MdCodeSpanCell(command.PerformedBy)
		}
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(command.Name),
			runBy,
			toolutil.EscapeMdTableCell(command.Description),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(orbitActionQuery, "run a graph query, the query_graph command"),
		toolutil.HintAction(orbitActionSchema, "read the graph schema, the get_graph_schema command"))
	return b.String()
}

// FormatSkillListMarkdown renders the deployed skills as a table.
func FormatSkillListMarkdown(out SkillListOutput) string {
	if len(out.Skills) == 0 {
		return toolutil.EmptyMessage("Orbit skills")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Orbit Skills", len(out.Skills), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Skill", "Version", "Description"))
	for _, skill := range out.Skills {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(skill.Name),
			toolutil.EscapeMdTableCell(skill.Version),
			toolutil.EscapeMdTableCell(skill.Description),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(orbitActionSkillGet, "list the files of one skill by its name"))
	return b.String()
}

// FormatSkillGetMarkdown renders one skill as the card of one object: its
// version and compatibility, then its files as a nested collection with the
// path, size and digest of each.
func FormatSkillGetMarkdown(out SkillGetOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Skill")
	c.Code("Name", out.Name)
	c.Field("Version", out.Version)
	c.Text("Compatibility", out.Compatibility)
	c.Field("Server version", out.ServerVersion)
	if len(out.Files) > 0 {
		table := c.Table("Files", "Path", "Bytes", "SHA-256")
		for _, file := range out.Files {
			table.Row(
				toolutil.MdCodeSpanCell(file.Path),
				strconv.Itoa(file.Size),
				toolutil.EscapeMdTableCell(file.SHA256),
			)
		}
	}
	c.End(toolutil.HintAction(orbitActionSkillFile, "read one of these files by the skill name and its path"))
	return b.String()
}

// FormatSkillFileMarkdown renders one skill file as the card of one object:
// where it is and its media type, then the file in a fence sized to it, since
// a skill file is Markdown or code GitLab wrote and may hold fences of its
// own.
func FormatSkillFileMarkdown(out SkillFileOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Skill File")
	c.Code("Skill", out.Name)
	c.Code("Path", out.Path)
	c.Field("Content type", out.ContentType)
	c.Fence("", skillFileLanguage(out.Path), out.Content)
	c.End(toolutil.HintAction(orbitActionSkillGet, "list the other files of this skill"))
	return b.String()
}

// skillFileLanguage is the fence language of a skill file, read from its
// extension: Markdown and Python are what the skills of 2026-10 held, and
// anything else is fenced as text.
func skillFileLanguage(path string) string {
	switch {
	case strings.HasSuffix(path, ".md"):
		return "markdown"
	case strings.HasSuffix(path, ".py"):
		return "python"
	default:
		return "text"
	}
}

// formatOrbitNotFound returns a [*mcp.CallToolResult] with actionable
// hints when an Orbit resource is not found. Used by all Orbit MCP
// tool handlers to provide LLM-friendly output for HTTP 404.
func formatOrbitNotFound(out orbitNotFoundOutput) *mcp.CallToolResult {
	if len(out.Hints) > 0 {
		return toolutil.NotFoundResult(out.Resource, out.Identifier, out.Hints...)
	}
	return toolutil.NotFoundResult(
		out.Resource, out.Identifier,
		"Verify GitLab Orbit is enabled on GitLab.com for the requested token",
		"Check that the token can access a Knowledge Graph-enabled namespace or project",
	)
}

// FormatStatusMarkdown renders the health of the Orbit service as the card of
// one object: the overall state and version, then the components as a nested
// collection. A user Orbit is not available to never reaches the card: GitLab
// answers that user's status with null, which [Status] reports as an error.
func FormatStatusMarkdown(out StatusOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Status")

	if out.Status == "" && out.Version == "" && len(out.Components) == 0 {
		c.Note("No Orbit status data returned.")
		c.End(toolutil.HintAction(orbitActionGraphStatus, hintGraphStatus))
		return b.String()
	}

	c.Field("Status", out.Status)
	c.Field("Version", out.Version)

	if len(out.Components) > 0 {
		table := c.Table("Components", "Component", "Status")
		for _, component := range out.Components {
			// Both come back from GitLab's GraphQL API as a free string and an
			// enum this repository does not constrain.
			table.Row(
				toolutil.EscapeMdTableCell(component.Name),
				toolutil.EscapeMdTableCell(component.Status),
			)
		}
	}

	c.End(toolutil.HintAction(orbitActionGraphStatus, hintGraphStatus))
	return b.String()
}

// FormatSchemaMarkdown renders the Knowledge Graph schema as the card of one
// object: the three type counts, then the domains as a nested collection. The
// compact text GitLab answers the llm format with is the whole response, so it
// is rendered as the card's body instead.
//
// Its next steps lead to the query language and then to a query. They used to
// lead to orbit.tools for "the live query and tool manifest", which is the
// manifest of the MCP tools Orbit serves (list_commands and invoke_command on
// GitLab.com, read 2026-10-06) and describes no query: the grammar is what
// orbit.dsl returns, read from the query_graph command since issue 1414.
//
// The edge types and the nodes GitLab answered expanded are written out too
// (issue 1311). The card used to stop at the counts and the domains, so the
// relationship names and the properties a query is built from were in the
// structured output alone, and a client that hands the model the text, as
// most do on the default surface, left it to guess them while the last step
// spoke of "the node and edge types listed here". A schema with nodes and
// none of them expanded therefore adds a step saying how to ask for their
// properties.
func FormatSchemaMarkdown(out SchemaOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Schema")
	dslHint := toolutil.HintAction(orbitActionDSL, "read the grammar a query is written in")
	queryHint := toolutil.HintAction(orbitActionQuery, "run a query naming the node and edge types listed here")
	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(dslHint, queryHint)
		return b.String()
	}
	c.Int("Domains", int64(len(out.Domains)))
	c.Int("Nodes", int64(len(out.Nodes)))
	c.Int("Edges", int64(len(out.Edges)))
	if len(out.Domains) > 0 {
		table := c.Table("Domains", "Domain", "Nodes")
		for _, domain := range out.Domains {
			table.Row(
				toolutil.EscapeMdTableCell(domain.Name),
				toolutil.EscapeMdTableCell(strings.Join(domain.NodeNames, ", ")),
			)
		}
	}
	if len(out.Edges) > 0 {
		table := c.Table("Edge types", "Edge", "Source -> target", "Description")
		for _, edge := range out.Edges {
			table.Row(
				toolutil.EscapeMdTableCell(edge.Name),
				toolutil.EscapeMdTableCell(edgeVariants(edge.Variants)),
				toolutil.EscapeMdTableCell(edge.Description),
			)
		}
	}
	expanded := expandedNodes(out.Nodes)
	for _, node := range expanded {
		writeSchemaNode(c, node)
	}
	hints := []string{toolutil.NullEntriesHint(out.partial), dslHint}
	if len(out.Nodes) > 0 && len(expanded) == 0 {
		hints = append(hints, toolutil.HintAction(orbitActionSchema,
			"read the properties of the node types a query reads: name them in expand, or set format=llm for the schema as compact text"))
	}
	c.End(append(hints, queryHint)...)
	return b.String()
}

// expandedNodes returns the nodes the schema carries properties for, which
// are the ones named in expand, in the order GitLab sent them.
func expandedNodes(nodes []SchemaNode) []SchemaNode {
	var expanded []SchemaNode
	for _, node := range nodes {
		if len(node.Properties) > 0 {
			expanded = append(expanded, node)
		}
	}
	return expanded
}

// writeSchemaNode writes one expanded node as a section of the schema card:
// its domain, description, key and label as rows, and its properties as a
// nested collection.
func writeSchemaNode(c *toolutil.Card, node SchemaNode) {
	section := c.Section("Node " + node.Name)
	section.Field("Domain", node.Domain)
	section.Field("Description", node.Description)
	section.Field("Primary key", node.PrimaryKey)
	section.Field("Label field", node.LabelField)
	table := section.Table("Properties", "Property", "Type", "Nullable", "Values", "Text search", "Default column")
	for _, property := range node.Properties {
		table.Row(
			toolutil.EscapeMdTableCell(property.Name),
			toolutil.EscapeMdTableCell(property.DataType),
			toolutil.BoolEmoji(property.Nullable),
			toolutil.EscapeMdTableCell(strings.Join(property.EnumValues, ", ")),
			schemaFlagEmoji(property.TextSearchable),
			schemaFlagEmoji(property.DefaultColumn),
		)
	}
}

// schemaFlagEmoji renders one of a property's nullable flags (text_searchable,
// default_column) so a Markdown-only client reads it: a tick or a cross when
// GitLab said, and a question mark when it did not, which keeps an unknown
// value apart from an explicit false.
func schemaFlagEmoji(v *bool) string {
	if v == nil {
		return toolutil.EmojiQuestion
	}
	return toolutil.BoolEmoji(*v)
}

// edgeVariants renders the source and target pairs an edge type joins.
func edgeVariants(variants []SchemaEdgeVariant) string {
	pairs := make([]string, 0, len(variants))
	for _, variant := range variants {
		pairs = append(pairs, variant.SourceType+" -> "+variant.TargetType)
	}
	return strings.Join(pairs, ", ")
}

// FormatToolsMarkdown renders the Orbit tool manifest as a table: a collection
// of objects that share columns.
//
// The name goes in a code span through the cell form of the span writer. It
// used to be stripped of every backtick it held and then run through the cell
// escaper inside a hand-written span, which showed "&#124;" as those five
// characters and quietly deleted part of the name.
//
// The tools listed are Orbit's own, which a query sent through orbit.query
// does not use, so the next steps lead to the grammar and the names a query
// is built from rather than to the parameters these tools declare.
func FormatToolsMarkdown(out ToolsOutput) string {
	if len(out.Tools) == 0 {
		return toolutil.EmptyMessage("Orbit tools")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Orbit Tools", len(out.Tools), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Tool", "Description"))
	for _, tool := range out.Tools {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.MdCodeSpanCell(tool.Name),
			toolutil.EscapeMdTableCell(tool.Description),
		))
	}
	toolutil.WriteListFooter(&b, toolutil.PaginationOutput{}, false,
		toolutil.HintAction(orbitActionDSL, "read the grammar a graph query is written in"),
		toolutil.HintAction(orbitActionSchema, "read the node and edge names a graph query names"))
	return b.String()
}

// FormatDSLMarkdown renders the Orbit query language as the card of one object:
// the command a query runs as, its grammar and the JSON Schema of its input,
// each inside a fence sized to it, or the compact text GitLab answers the llm
// format with as the whole body.
//
// The grammar names no entity, so every shape of the card ends on the action
// that lists them, and the card says so when GitLab described no query command
// at all, which is also what a caller is told while the route this action read
// until issue 1414, GET /orbit/schema/dsl, answers 404.
func FormatDSLMarkdown(out DSLOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Query Language")
	schemaHint := toolutil.HintAction(orbitActionSchema, "read the entities, properties and relationship types a query names")
	queryHint := toolutil.HintAction(orbitActionQuery, "run a query written in this language, sent as text")
	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(queryHint, schemaHint)
		return b.String()
	}
	if out.Name == "" && out.Description == "" && out.Parameters == nil {
		c.Note("GitLab described no query command, so no query language was returned.")
		c.End(schemaHint)
		return b.String()
	}
	c.Field("Command", out.Name)
	if out.Description != "" {
		c.Fence("Grammar", "text", out.Description)
	}
	if out.Parameters != nil {
		c.Fence("Input schema", "json", prettyAny(out.Parameters))
	}
	c.End(queryHint, schemaHint)
	return b.String()
}

// FormatQueryMarkdown renders one query result as the card of one object: what
// was asked and how much came back, then the query text and the rows as fenced
// bodies.
func FormatQueryMarkdown(out QueryOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Query Result")
	hints := []string{
		toolutil.HintAction(orbitActionGraphStatus, "check indexing when a result looks stale or incomplete"),
		toolutil.HintAction(orbitActionDSL, "read the grammar the next query is written in"),
	}

	if out.FormattedText != "" {
		c.Fence("", "text", out.FormattedText)
		c.End(hints...)
		return b.String()
	}

	c.Field("Query type", out.QueryType)
	// Int, not Count: a raw query answers row_count on every call, and a zero
	// is the count of a query that matched nothing, not "GitLab did not say".
	// A formatted answer carries no count: one with text returned above, and one
	// GitLab answered with no text gets here with a nil count, which is not zero.
	if out.RowCount != nil {
		c.Int("Row count", *out.RowCount)
	}
	if len(out.RawQueryStrings) > 0 {
		section := c.Section("Raw Query Strings")
		for _, raw := range out.RawQueryStrings {
			section.Fence("", "text", raw)
		}
	}
	if out.Result != nil {
		c.Fence("Result", "json", prettyAny(out.Result))
	}
	c.End(hints...)
	return b.String()
}

// hintAccessGate is the one next step of a group GitLab.com serves no index
// for because of its access: a query would be refused the same way, and the
// cluster's health says nothing about one group's access.
const hintAccessGate = "Orbit access is set on the top-level group on GitLab.com: a license or a running trial there serves the index, which this status shows once it does"

// FormatGraphStatusMarkdown renders Orbit indexing status as the card of one
// object: whether Orbit is on, the top-level group's Orbit access and trial,
// how much is indexed, how the last run went, and the per-domain node counts
// as a nested collection.
//
// Since Orbit's general availability GitLab.com serves a group's index under
// LICENSED or TRIAL_ACTIVE access, and answers a top-level group with no
// access it serves an index under with its access and no index. The card then
// says so in a line of its own ([graphStatusAccessNote]), since a missing index
// reads as an empty graph to a model that has not read the access row, and its
// next step leads to the access rather than to a query GitLab would refuse. An
// index GitLab answered all the same keeps the card of any other index.
func FormatGraphStatusMarkdown(out GraphStatusOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Graph Status")
	hints := []string{
		toolutil.HintAction(orbitActionQuery, "query the graph once indexing reaches a healthy state"),
		toolutil.HintAction(orbitActionStatus, "check the cluster itself when indexing never starts"),
	}
	if out.Access != nil && !out.Access.Serves() && !out.HasIndex() {
		hints = []string{hintAccessGate}
	}

	if out.Enabled != nil {
		c.Bool("Orbit enabled", *out.Enabled)
	}
	c.Time("Enabled at", out.EnabledAt)
	writeGraphStatusAccess(c, out.Access, out.Trial)
	if out.Projects != nil {
		c.Int("Indexed projects", out.Projects.Indexed)
		c.Int("Total known projects", out.Projects.TotalKnown)
		c.Int("Projects not indexed", out.Projects.NotIndexed)
		c.Int("Projects out of indexing attempts", out.Projects.Gaps)
	}
	if out.Indexing != nil {
		c.Field("Indexing state", out.Indexing.State)
		c.Time("Last completed at", out.Indexing.LastCompletedAt)
		if len(out.Indexing.Areas) > 0 {
			table := c.Table("Areas", "Area", "State")
			for _, area := range out.Indexing.Areas {
				table.Row(toolutil.EscapeMdTableCell(area.Name), toolutil.EscapeMdTableCell(area.State))
			}
		}
	}
	if len(out.Domains) > 0 {
		table := c.Table("Domains", "Domain", "Counts")
		for _, domain := range out.Domains {
			table.Row(
				toolutil.EscapeMdTableCell(domain.Name),
				toolutil.EscapeMdTableCell(domainCounts(domain.Items)),
			)
		}
	}
	c.Note(graphStatusAccessNote(out))
	c.End(hints...)
	return b.String()
}

// writeGraphStatusAccess writes a top-level group's or the instance's Orbit
// access as rows and its trial as a nested object, each as GitLab spelled it,
// and nothing for a subgroup or a project, for which GitLab answers both null.
func writeGraphStatusAccess(c *toolutil.Card, access *GraphStatusAccess, trial *GraphStatusTrial) {
	if access != nil {
		c.Field("Orbit access", access.State)
		c.Field("Access reason", access.Reason)
		c.Field("Turn-on denial reason", access.TurnOnDenialReason)
	}
	if trial == nil {
		return
	}
	sub := c.Sub("Orbit trial")
	sub.Field("State", trial.State)
	sub.Time("Expires on", trial.ExpiresOn)
	if trial.Credits != nil {
		sub.Field("Credits remaining", formatCredits(trial.Credits.Remaining))
		sub.Field("Credits total", formatCredits(trial.Credits.Total))
	}
	if trial.Offer != nil {
		if trial.Offer.DurationDays != nil {
			sub.Int("Offered trial days", *trial.Offer.DurationDays)
		}
		sub.Field("Offered trial credits", formatCredits(trial.Offer.InitialCredits))
	}
}

// formatCredits renders a credit count GitLab sends as a Float, with no
// trailing zeros, or nothing when GitLab sent null. Zero is written, since a
// trial with no credits left is an answer.
func formatCredits(credits *float64) string {
	if credits == nil {
		return ""
	}
	return strconv.FormatFloat(*credits, 'f', -1, 64)
}

// graphStatusAccessNote is the line the card ends on when the top-level group's
// Orbit access explains its index: an index missing under a state GitLab.com
// serves none under, an index missing under one it does (Orbit off, or else
// the causes GitLab's description of the field gives for null), or an index a
// trial serves, which ends. It is empty for any other index, and for a
// subgroup or a project, which carry no access.
//
// It is a chain of early returns rather than a tagless switch because a case
// expression carries no statement counter, so gremlins reads its mutants as
// unreached and never runs them, whatever the tests do.
func graphStatusAccessNote(out GraphStatusOutput) string {
	access := out.Access
	if access == nil {
		return ""
	}
	if out.HasIndex() {
		if access.State == AccessTrialActive {
			return "Orbit is served on a trial, which ends on its last day or when its credits run out."
		}
		return ""
	}
	if !access.Serves() {
		return "Orbit access is " + toolutil.EscapeMdTableCell(access.State) +
			": GitLab.com serves a group's Orbit index and queries under LICENSED or TRIAL_ACTIVE access, " +
			"so the index is missing here because of the access, not because the graph is empty."
	}
	if out.Enabled != nil && !*out.Enabled {
		return "The group has Orbit access and Orbit is off for it, which is why GitLab answered no index."
	}
	return "The group has Orbit access and GitLab answered no index, which GitLab answers when Orbit is off for the top-level group, " +
		"is not available to the token's user, or the user is below the Reporter role there."
}

// domainCounts renders one domain's node counts as the "Name: count" list the
// cell shows.
func domainCounts(items []GraphStatusDomainItem) string {
	counts := make([]string, 0, len(items))
	for _, item := range items {
		counts = append(counts, item.Name+": "+strconv.FormatInt(item.Count, 10))
	}
	return strings.Join(counts, ", ")
}

// prettyAny returns a pretty-printed JSON string for any value, or
// the result of [fmt.Sprint] when encoding fails. Used to render
// Orbit query results in Markdown.
func prettyAny(value any) string {
	buf, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(buf)
}

// FormatUpdateMarkdown renders the group orbit.update turned Orbit on or off
// for, with the state it set, and a next step to read the group's indexing.
func FormatUpdateMarkdown(out UpdateOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Update")
	c.Bool("Enabled", out.Enabled)
	writeMutationGroup(c, out.Group)
	c.End(toolutil.HintAction(orbitActionGraphStatus, hintGraphStatus))
	return b.String()
}

// FormatStartTrialMarkdown renders the group orbit.start_trial started an Orbit
// trial for, with a next step to read the group's access and trial.
func FormatStartTrialMarkdown(out StartTrialOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Start Trial")
	writeMutationGroup(c, out.Group)
	c.End(toolutil.HintAction(orbitActionGraphStatus, hintGraphStatus))
	return b.String()
}

// The next steps the three administrator writes end on. Each names an action
// the same self-managed catalog serves, never orbit.graph_status, which only
// a GitLab.com catalog holds (issue 2083).
const (
	hintExcludeGroup   = "keep a top-level group out of Orbit indexing on this instance"
	hintUnexcludeGroup = "lift the exclusion and let automatic indexing reach the group again"
	hintExcludeAgain   = "exclude the group from Orbit indexing again"
)

// FormatInstanceStartTrialMarkdown renders the instance Orbit access after the
// trial started and the trial itself, with the rows orbit.graph_status writes a
// group's under.
func FormatInstanceStartTrialMarkdown(out InstanceStartTrialOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Instance Start Trial")
	writeGraphStatusAccess(c, out.Access, out.Trial)
	c.End(toolutil.HintAction(orbitActionExcludeGroup, hintExcludeGroup))
	return b.String()
}

// FormatExcludeGroupMarkdown renders the group orbit.exclude_group excluded
// from Orbit automatic indexing.
func FormatExcludeGroupMarkdown(out ExcludeGroupOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Exclude Group")
	writeMutationGroup(c, out.Group)
	c.End(toolutil.HintAction(orbitActionUnexcludeGroup, hintUnexcludeGroup))
	return b.String()
}

// FormatUnexcludeGroupMarkdown renders the group orbit.unexclude_group restored
// to Orbit automatic indexing.
func FormatUnexcludeGroupMarkdown(out UnexcludeGroupOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Unexclude Group")
	writeMutationGroup(c, out.Group)
	c.End(toolutil.HintAction(orbitActionExcludeGroup, hintExcludeAgain))
	return b.String()
}

// FormatUpdateSettingsMarkdown renders the user's Orbit agent settings after
// orbit.update_settings changed them.
func FormatUpdateSettingsMarkdown(out UpdateSettingsOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Orbit Settings")
	if s := out.Settings; s != nil {
		c.BoolPtr("Enabled", s.Enabled)
		c.BoolPtr("Agent enabled", s.OrbitAgentEnabled)
		c.BoolPtr("Agentic chat enabled", s.OrbitAgenticChatEnabled)
		c.BoolPtr("Other foundational agents enabled", s.OrbitOtherFoundationalAgentsEnabled)
		c.BoolPtr("Custom agents enabled", s.OrbitCustomAgentsEnabled)
	} else {
		c.Note("GitLab answered no Orbit settings.")
	}
	if namespace := out.GoverningNamespace; namespace != nil {
		c.Field("Billing group", fmt.Sprintf("%s (%d)", namespace.FullPath, namespace.ID))
	}
	c.End()
	return b.String()
}

// writeMutationGroup writes the group a group-scoped Orbit mutation returned,
// its full path linked to its page. Card.Link escapes both halves.
func writeMutationGroup(c *toolutil.Card, group *MutationGroup) {
	if group == nil {
		return
	}
	if group.WebURL != "" {
		c.Link("Group", group.FullPath, group.WebURL)
	} else {
		c.Field("Group", group.FullPath)
	}
	c.Field("Name", group.Name)
}
