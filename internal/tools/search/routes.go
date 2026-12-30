// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const searchTypeSchemaDescription = "Search backend to request: 'basic' is GitLab's default search. With Premium or Ultimate, 'advanced' is the Elasticsearch or OpenSearch one and 'zoekt' exact code search, each of which the instance must have enabled."

// searchTypeNeeds says which backends a license pays for: GitLab keeps both
// advanced search and exact code search to the features of a Premium license
// (elastic_search and zoekt_code_search in
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee), and Community
// Edition's supported_search_types holds basic alone.
func searchTypeNeeds() map[string]string {
	return toolutil.ValueNeeds("search_type", map[string]string{
		string(gl.AdvancedSearch): "premium", string(gl.ZoektSearch): "premium",
	})
}

func searchTypeEnumValues() []any {
	values := make([]any, 0, len(allowedSearchTypes))
	for _, value := range allowedSearchTypes {
		values = append(values, value)
	}
	return values
}

func searchInputSchema[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("search input schema: %v", err))
	}
	if property := schema.Properties["search_type"]; property != nil {
		property.Description = searchTypeSchemaDescription
		property.Enum = searchTypeEnumValues()
	}
	if property := schema.Properties["num_context_lines"]; property != nil {
		property.Minimum = new(0.0)
		property.Maximum = new(float64(maxContextLines))
	}
	return schema
}

func searchInputSchemaMap[T any]() map[string]any {
	data, err := json.Marshal(searchInputSchema[T]())
	searchSchemaPanic("marshal", err)
	var schema map[string]any
	searchSchemaPanic("unmarshal", json.Unmarshal(data, &schema))
	return schema
}

func searchSchemaPanic(operation string, err error) {
	if err != nil {
		panic(fmt.Sprintf("search input schema %s: %v", operation, err))
	}
}

func searchRoute[T, R any](client *gitlabclient.Client, fn func(context.Context, *gitlabclient.Client, T) (R, error)) toolutil.ActionRoute {
	route := toolutil.RouteAction(client, fn).WithMemberNeeds(searchTypeNeeds())
	route.InputSchema = searchInputSchemaMap[T]()
	return route
}

// markdownForResult dispatches search output types to their Markdown formatter.
func markdownForResult(result any) *mcp.CallToolResult {
	switch v := result.(type) {
	case CodeOutput:
		return toolutil.ToolResultWithMarkdown(FormatCodeMarkdown(v))
	case MergeRequestsOutput:
		return toolutil.ToolResultWithMarkdown(FormatMRsMarkdown(v))
	case IssuesOutput:
		return toolutil.ToolResultWithMarkdown(FormatIssuesMarkdown(v))
	case CommitsOutput:
		return toolutil.ToolResultWithMarkdown(FormatCommitsMarkdown(v))
	case MilestonesOutput:
		return toolutil.ToolResultWithMarkdown(FormatMilestonesMarkdown(v))
	case NotesOutput:
		return toolutil.ToolResultWithMarkdown(FormatNotesMarkdown(v))
	case ProjectsOutput:
		return toolutil.ToolResultWithMarkdown(FormatProjectsMarkdown(v))
	case SnippetsOutput:
		return toolutil.ToolResultWithMarkdown(FormatSnippetsMarkdown(v))
	case UsersOutput:
		return toolutil.ToolResultWithMarkdown(FormatUsersMarkdown(v))
	case WikiOutput:
		return toolutil.ToolResultWithMarkdown(FormatWikiMarkdown(v))
	default:
		return nil
	}
}
