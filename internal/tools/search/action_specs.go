// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The spec names of the search actions. A spec name is what the specs below
// are registered with, and it resolves to no action on its own: RelatedActions
// names the canonical ID, the name under the catalog's search domain.
const (
	specCode          = "code"
	specProjects      = "projects"
	specMergeRequests = "merge_requests"
	specIssues        = "issues"
	specCommits       = "commits"
	specMilestones    = "milestones"
	specNotes         = "notes"
	specSnippets      = "snippets"
	specUsers         = "users"
	specWiki          = "wiki"
	specGLQL          = "glql"
	specGLQLSchema    = "glql_schema"
	specSemanticCode  = "semantic_code"
)

// The canonical search action IDs the RelatedActions metadata names. Each is
// written whole, as most domains write their IDs, and
// TestSearchActionIDs_AreTheSpecNamesUnderTheCatalogDomain holds it to its
// spec name under the search domain, so a rename cannot leave a cross-link
// pointing at an action that is no longer there.
const (
	actionSearchCode          = "search.code"
	actionSearchProjects      = "search.projects"
	actionSearchMergeRequests = "search.merge_requests"
	actionSearchIssues        = "search.issues"
	actionSearchCommits       = "search.commits"
	actionSearchMilestones    = "search.milestones"
	actionSearchNotes         = "search.notes"
	actionSearchSnippets      = "search.snippets"
	actionSearchUsers         = "search.users"
	actionSearchWiki          = "search.wiki"
	actionSearchGLQL          = "search.glql"
	actionSearchGLQLSchema    = "search.glql_schema"
	actionSearchSemanticCode  = "search.semantic_code"
)

// The canonical IDs of the other domains' actions this one cross-links to.
// Each is the ID a caller passes, which is not the tail of the individual
// tool name: gitlab_project_members_list is project.members, and reading the
// tool name backwards produced the project.members_list that named nothing.
const (
	actionProjectMembers       = "project.members"
	actionProjectMilestoneGet  = "project.milestone_get"
	actionProjectMilestoneList = "project.milestone_list"
	actionIssueNoteList        = "issue.note_list"
	actionRepositoryFileGet    = "repository.file_get"
	actionRepositoryTree       = "repository.tree"
)

// ActionSpecs returns canonical specs for GitLab search actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		searchCodeSpec(client),
		searchReadSpec(specMergeRequests, searchRoute(client, MergeRequests), "gitlab_search_merge_requests"),
		searchReadSpec(specIssues, searchRoute(client, Issues), "gitlab_search_issues"),
		searchReadSpec(specCommits, searchRoute(client, Commits), "gitlab_search_commits"),
		searchReadSpec(specMilestones, searchRoute(client, Milestones), "gitlab_search_milestones"),
		searchReadSpec(specNotes, searchRoute(client, Notes), "gitlab_search_notes"),
		searchProjectsSpec(client),
		searchReadSpec(specSnippets, searchRoute(client, Snippets), "gitlab_search_snippets"),
		searchReadSpec(specUsers, searchRoute(client, Users), "gitlab_search_users"),
		searchReadSpec(specWiki, searchRoute(client, Wiki), "gitlab_search_wiki"),
		glqlSpec(client),
		glqlSchemaSpec(client),
		semanticCodeSpec(client),
	}
}

// The individual tools of the GLQL and semantic search actions, named domain
// first as every new action is.
const (
	glqlTool         = "gitlab_search_glql"
	glqlSchemaTool   = "gitlab_search_glql_schema"
	semanticCodeTool = "gitlab_search_semantic_code"
)

// glqlSpec is the GLQL query, POST /glql (Free, GitLab 18.7). GitLab calls the
// POST a read-only operation and grants it to a read_api token, so the action
// is a read.
func glqlSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := searchReadOptions(glqlTool)
	options.Usage = "Run a GLQL (GitLab Query Language) query over work items, merge requests, pipelines, jobs, projects and the other sources search.glql_schema lists, " +
		"across a project or a group. glql_yaml is either the bare query, such as project = \"group/project\" AND type = Issue AND state = opened, " +
		"or YAML with a query key and optional fields (comma-separated, title by default), group, project, limit (1 to 100), sort (such as created desc) and mode (analytics, with dimensions and metrics) keys. " +
		"Answers up to limit nodes with the requested fields and data.pageInfo. To read the next page, send the same glql_yaml with after set to data.pageInfo.endCursor. " +
		"A query GitLab cannot compile is refused with its reason. Served by GitLab 18.7 and later."
	options.Aliases = []string{glqlTool, "GitLab Query Language", "run a GLQL query", "glql query", "query work items with GLQL", "filter merge requests with a query language"}
	options.Tags = append(options.Tags, "glql", "query", "work_item", "merge_request", "analytics")
	options.RelatedActions = []string{actionSearchGLQLSchema, actionSearchIssues, actionSearchMergeRequests}
	options.IndividualTool.Description = "Run a GLQL (GitLab Query Language) query across a project or group. " +
		"Returns: the matching nodes with the fields the query asks for, the field definitions, the total count and the cursor of the next page. " +
		"See also: gitlab_search_glql_schema, gitlab_search_issues, gitlab_search_merge_requests."
	return toolutil.NewReadActionSpec(specGLQL, toolutil.RouteAction(client, GLQL), options)
}

// glqlSchemaSpec is the GLQL schema read, GET /glql/schema (Free, GitLab
// 19.3), which GitLab serves to every caller, with or without a token.
func glqlSchemaSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := searchReadOptions(glqlSchemaTool)
	options.Usage = "Read the GLQL schema before writing a query for search.glql: each data source (WorkItems, MergeRequests, Pipelines, Jobs, Projects and more) with, per query mode, " +
		"the scopes it can be queried in, its filter, display and sort fields and, in analytics mode, its dimensions and metrics, plus the operators, value kinds, reference types, functions and display types of the language. " +
		"Takes no parameters and answers the same document to every caller. Served by GitLab 19.3 and later."
	options.Aliases = []string{glqlSchemaTool, "GLQL schema", "GLQL fields and operators", "what can a GLQL query filter on", "GitLab Query Language reference"}
	options.Tags = append(options.Tags, "glql", "query", "schema")
	options.RelatedActions = []string{actionSearchGLQL}
	options.IndividualTool.Description = "Read the GLQL (GitLab Query Language) schema. " +
		"Returns: the data sources with the filter, display and sort fields of each query mode, and the operators, value kinds, reference types, functions and display types a query can use. " +
		"See also: gitlab_search_glql."
	return toolutil.NewReadActionSpec(specGLQLSchema, toolutil.RouteAction(client, GLQLSchema), options)
}

// semanticCodeSpec is the semantic code search of a project, GET
// /projects/:id/search/semantic (Premium, with a GitLab Duo add-on, GitLab
// 18.11, beta).
func semanticCodeSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := searchReadOptions(semanticCodeTool)
	options.Usage = "Search one project's code by meaning rather than by keyword, for when the exact symbol or file name is unknown or to find how a behavior is implemented. " +
		"query is a concise natural language description (such as rate limiting logic), directory_path narrows it to a relative directory, " +
		"limit (1 to 100, 20 by default) caps the files answered and knn (1 to 100, 64 by default) sets the nearest neighbors retrieved. " +
		"Answers the matching files with their merged line ranges, each with a 0.0 to 1.0 relevance score, and an overall confidence. " +
		"Needs Premium or Ultimate with a GitLab Duo add-on and the code embeddings index set up by an administrator, which GitLab answers 404 without. " +
		"Use search.code for keyword and symbol search. Beta, served by GitLab 18.11 and later."
	options.Aliases = []string{semanticCodeTool, "semantic code search", "natural language code search", "search code by meaning", "find how a feature is implemented"}
	options.Tags = append(options.Tags, "code", "semantic", "duo", "ai")
	options.RelatedActions = []string{actionSearchCode, actionRepositoryFileGet}
	options.Edition = "premium"
	options.IndividualTool.Description = "Search a project's code by meaning, in natural language. " +
		"Returns: the matching files with their path, blob ID, URL, relevance score and merged line ranges with content, and the overall confidence. " +
		"See also: gitlab_search_code, gitlab_file_get."
	options.InputSchemaOverrides = []toolutil.InputSchemaOverride{
		toolutil.SchemaPropertyOverride("query", map[string]any{"maxLength": maxSemanticQueryRunes}),
		toolutil.SchemaPropertyOverride("directory_path", map[string]any{"maxLength": maxDirectoryPathRunes}),
		toolutil.SchemaPropertyOverride("knn", map[string]any{"minimum": minSemanticCount, "maximum": maxSemanticCount}),
		toolutil.SchemaPropertyOverride("limit", map[string]any{"minimum": minSemanticCount, "maximum": maxSemanticCount}),
	}
	return toolutil.NewReadActionSpec(specSemanticCode, toolutil.RouteAction(client, SemanticCode), options)
}

func searchCodeSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := searchReadOptions("gitlab_search_code")
	options.Usage = "Search code blobs and file contents. Use for text, symbols, snippets, or filenames inside repositories. Do not use for project or repository name discovery. num_context_lines asks advanced or exact search for more or fewer lines around each match, and regex chooses a regular expression or literal text on exact search. A group or instance search leaves archived projects out unless include_archived is true."
	options.Aliases = []string{"code search", "file content search", "find code", "search repository files"}
	options.Tags = append(options.Tags, "code", "blob", "file_content")
	options.RelatedActions = []string{actionSearchProjects, actionRepositoryFileGet, actionRepositoryTree}
	options.IndividualTool.Description = "Search code blobs across global, group, or project scope. Returns: matching blobs with file path, basename, ref, the line the snippet starts on, the snippet, project ID, and pagination metadata. On basic search a file that matched by its path also carries its blob ID, and its snippet is the start of the file rather than the lines around a match. On exact search such a file carries its path in place of a snippet. num_context_lines (0 to 20) sets the lines around each match on advanced and exact search, and regex chooses between a regular expression and literal text on exact search. See also: gitlab_search_projects, gitlab_file_get, gitlab_repository_tree."
	return toolutil.NewReadActionSpec(specCode, searchRoute(client, Code), options)
}

func searchProjectsSpec(client *gitlabclient.Client) toolutil.ActionSpec {
	options := searchReadOptions("gitlab_search_projects")
	options.Usage = "Search project records by fuzzy project name, path fragment, namespace, or description. Use for broad discovery across many projects. If the prompt gives one exact namespace path like group/project and asks for metadata, use project.get instead. Do not use for code contents."
	options.Aliases = []string{"project search", "repository search", "find projects", "find repositories"}
	options.Tags = append(options.Tags, "project", "repository", "namespace")
	options.RelatedActions = []string{"project.get", "project.list", actionSearchCode}
	options.IndividualTool.Description = "Search projects globally or within a group by name, path, or description. Returns: matching projects with namespace, visibility, default branch, and web URL plus pagination metadata. See also: gitlab_project_get, gitlab_project_list, gitlab_search_code."
	options.InputSchemaOverrides = orderOverrides(createdOrderFields)
	return toolutil.NewReadActionSpec(specProjects, searchRoute(client, Projects), options)
}

func searchReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	options := searchReadOptions(individualTool)
	decorateSearchMeta(&options, individualTool)
	return toolutil.NewReadActionSpec(name, route, options)
}

// decorateSearchMeta fills non-generic Usage, natural-language Aliases,
// canonical RelatedActions, and the "Returns: … See also: …" individual-tool
// description for the per-scope search actions that would otherwise inherit
// the generic placeholder metadata from searchReadOptions. It is a no-op for
// tools whose dedicated spec builders (code, projects) already set rich
// metadata (1:1 audit R-META).
func decorateSearchMeta(options *toolutil.ActionSpecOptions, individualTool string) {
	meta, ok := searchActionMeta[individualTool]
	if !ok {
		return
	}
	if meta.usage != "" {
		options.Usage = meta.usage
	}
	if len(meta.aliases) > 0 {
		options.Aliases = append([]string(nil), meta.aliases...)
	}
	options.Tags = append(options.Tags, meta.tags...)
	if len(meta.related) > 0 {
		options.RelatedActions = append([]string(nil), meta.related...)
	}
	if meta.description != "" {
		options.IndividualTool.Description = meta.description
	}
	options.InputSchemaOverrides = append(options.InputSchemaOverrides, meta.overrides...)
}

// searchActionMetaEntry is the discovery metadata for one search action.
type searchActionMetaEntry struct {
	usage       string
	aliases     []string
	tags        []string
	related     []string
	description string
	overrides   []toolutil.InputSchemaOverride
}

// searchActionMeta maps each per-scope search tool to its discovery metadata.
// The query runs across global, group, or project scope depending on whether
// group_id or project_id is supplied (project_id takes priority over group_id).
var searchActionMeta = map[string]searchActionMetaEntry{
	"gitlab_search_merge_requests": {
		usage:       "Search merge requests by title and description across global, group (group_id), or project (project_id) scope. Use when the prompt names keywords from an MR rather than a specific MR IID in a known project. state narrows the results, and order_by with sort orders them by created_at or title.",
		overrides:   issuableOverrides(mergeRequestStates),
		aliases:     []string{"search merge requests", "search MRs", "full-text MR search", "find MRs by content"},
		tags:        []string{"merge_request"},
		related:     []string{actionSearchIssues, "merge_request.list", "merge_request.get"},
		description: "Search merge requests across global, group, or project scope. Returns: matching merge requests with title, state, author, source and target branches, and web URL plus pagination metadata. See also: gitlab_search_issues, gitlab_mr_list, gitlab_mr_get.",
	},
	"gitlab_search_issues": {
		usage:       "Search issues by title and description across global, group (group_id), or project (project_id) scope. Use when the prompt gives keywords. If it already names a project plus an issue number, use issue.get instead. state and confidential narrow the results, and order_by with sort orders them by created_at or title.",
		overrides:   issuableOverrides(issueStates),
		aliases:     []string{"search issues", "search tickets", "full-text issue search", "find issues by content"},
		tags:        []string{"issue"},
		related:     []string{actionSearchMergeRequests, "issue.list", "issue.get"},
		description: "Search issues across global, group, or project scope. Returns: matching issues with title, state, labels, assignees, author, and web URL plus pagination metadata. See also: gitlab_search_merge_requests, gitlab_issue_list, gitlab_issue_get.",
	},
	"gitlab_search_commits": {
		usage:       "Search commit messages across global, group (group_id), or project (project_id) scope. Use to find commits by message keywords. Use repository.commit_get when the SHA is already known.",
		aliases:     []string{"search commits", "search commit messages", "find commit by message", "full-text commit search"},
		tags:        []string{"commit"},
		related:     []string{actionSearchCode, "repository.commit_get", "repository.commit_list"},
		description: "Search commit messages across global, group, or project scope. Returns: matching commits with short and full SHA, title, message, author, and committed date plus pagination metadata. See also: gitlab_search_code, gitlab_commit_get, gitlab_commit_list.",
	},
	"gitlab_search_milestones": {
		usage:       "Search milestones by title and description across global, group (group_id), or project (project_id) scope. Use to locate a milestone by name when its ID is unknown.",
		aliases:     []string{"search milestones", "find milestone by name", "full-text milestone search"},
		tags:        []string{"milestone"},
		related:     []string{actionProjectMilestoneList, actionProjectMilestoneGet, actionSearchIssues},
		description: "Search milestones across global, group, or project scope. Returns: matching milestones with title, description, state, start and due dates, and web URL plus pagination metadata. See also: gitlab_milestone_list, gitlab_milestone_get, gitlab_search_issues.",
	},
	"gitlab_search_notes": {
		usage:       "Search note bodies within a single project (project_id is required). Use to find comments on issues, merge requests, or commits that mention given keywords.",
		aliases:     []string{"search notes", "search comments", "find notes by content", "full-text note search"},
		tags:        []string{"note", "comment"},
		related:     []string{actionSearchIssues, actionSearchMergeRequests, actionIssueNoteList},
		description: "Search note bodies within one project. Returns: matching notes with body, author, noteable type and ID, system and internal flags, and timestamps plus pagination metadata. See also: gitlab_search_issues, gitlab_search_merge_requests, gitlab_issue_note_list.",
	},
	"gitlab_search_snippets": {
		usage:       "Search snippet titles globally (no group or project scope). Use to locate a snippet by its title keywords across the instance.",
		aliases:     []string{"search snippets", "search snippet titles", "full-text snippet search"},
		tags:        []string{"snippet"},
		related:     []string{actionSearchCode, actionSearchProjects},
		description: "Search snippet titles globally. Returns: matching snippets with title, file name, description, visibility, author, project ID, web and raw URLs, and timestamps plus pagination metadata. See also: gitlab_search_code, gitlab_search_projects.",
	},
	"gitlab_search_users": {
		usage:       "Search users by name or username across global, group (group_id), or project (project_id) scope. Use to resolve a person to their user record before assigning or mentioning them.",
		overrides:   orderOverrides(createdOrderFields),
		aliases:     []string{"global user search", "find people by name", "look up user account", "full-text user search"},
		tags:        []string{"user"},
		related:     []string{"user.get", "user.list", actionProjectMembers},
		description: "Search users across global, group, or project scope. Returns: matching users with ID, username, name, state, avatar URL, and web URL plus pagination metadata. See also: gitlab_get_user, gitlab_list_users, gitlab_project_members_list.",
	},
	"gitlab_search_wiki": {
		usage:       "Search wiki page contents across global, group (group_id), or project (project_id) scope. Use to find wiki pages by their body or title keywords.",
		aliases:     []string{"search wiki", "search wiki content", "find wiki by content", "full-text wiki search"},
		tags:        []string{"wiki", "blob"},
		related:     []string{actionSearchCode, "wiki.list", "wiki.get", "group.wiki_get"},
		description: "Search wiki blobs across global, group, or project scope. Returns: the file of each matching wiki page with its path (the page slug plus the format's extension), ref, the line the snippet starts on, the snippet, its project ID and, from advanced search, its group ID (a page of a group wiki carries the group alone), and pagination metadata. On basic search a page whose file matched by its path also carries its blob ID, and its snippet is the start of the page. See also: gitlab_search_code, gitlab_wiki_list, gitlab_wiki_get, gitlab_group_wiki_get.",
	},
}

func searchReadOptions(individualTool string) toolutil.ActionSpecOptions {
	return toolutil.ActionSpecOptions{
		Aliases: []string{individualTool}, Usage: "Use to execute search domain action.", Tags: []string{"search"},
		OpenWorld:      true,
		OwnerPackage:   "search",
		IndividualTool: toolutil.IndividualToolSpec{Name: individualTool, Title: toolutil.TitleFromName(individualTool)},
	}
}
