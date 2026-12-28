// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// definitions.go lists the audit event types GitLab defines: the names an
// audit event carries, and the ones a streaming destination is filtered by.

package auditevents

import (
	"context"
	"fmt"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// opDefinitionList is the label the handler reports its errors under.
const opDefinitionList = "audit_event_kind_catalog_list"

const queryDefinitionList = `
query($first: Int, $last: Int, $after: String, $before: String) {
  auditEventDefinitions(first: $first, last: $last, after: $after, before: $before) {
    nodes {
      name
      description
      featureCategory
      milestone
      savedToDatabase
      streamed
      introducedByIssue
      introducedByMr
    }
    pageInfo {
      hasNextPage
      hasPreviousPage
      endCursor
      startCursor
    }
  }
}
`

// DefinitionListInput is a page of the audit event types.
type DefinitionListInput struct {
	toolutil.GraphQLCursorPaginationInput
}

// Definition is one audit event type as GitLab defines it.
type Definition struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	FeatureCategory string `json:"feature_category"`
	// Milestone is the GitLab release that added the type.
	Milestone string `json:"milestone"`
	// SavedToDatabase is true for a type the audit event lists show. One that
	// is only streamed is seen by a destination and nowhere else.
	SavedToDatabase bool `json:"saved_to_database"`
	// Streamed is true for a type GitLab sends to the destinations.
	Streamed          bool   `json:"streamed"`
	IntroducedByIssue string `json:"introduced_by_issue,omitempty"`
	IntroducedByMR    string `json:"introduced_by_mr,omitempty"`
}

// DefinitionListOutput is a page of the audit event types.
type DefinitionListOutput struct {
	toolutil.HintableOutput
	Definitions []Definition                     `json:"definitions"`
	Pagination  toolutil.GraphQLPaginationOutput `json:"pagination"`
	// partial says what GitLab left out of the page, for the card.
	partial string
}

// gqlDefinition is an audit event type as GitLab answers it.
type gqlDefinition struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	FeatureCategory   string `json:"featureCategory"`
	Milestone         string `json:"milestone"`
	SavedToDatabase   bool   `json:"savedToDatabase"`
	Streamed          bool   `json:"streamed"`
	IntroducedByIssue string `json:"introducedByIssue"`
	IntroducedByMR    string `json:"introducedByMr"`
}

// publish converts an audit event type.
func (d gqlDefinition) publish() Definition { return Definition(d) }

// DefinitionList lists the audit event types GitLab defines.
//
// Source: GitLab's GraphQL API, Query.auditEventDefinitions.
func DefinitionList(ctx context.Context, client *gitlabclient.Client, input DefinitionListInput) (DefinitionListOutput, error) {
	vars, err := input.Variables(queryDefinitionList)
	if err != nil {
		return DefinitionListOutput{}, fmt.Errorf("%s: %w", opDefinitionList, err)
	}
	var resp struct {
		Data struct {
			Definitions *struct {
				Nodes    []*gqlDefinition            `json:"nodes"`
				PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
			} `json:"auditEventDefinitions"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryDefinitionList, Variables: vars}, &resp, gl.WithContext(ctx))
	if err != nil {
		return DefinitionListOutput{}, toolutil.WrapErr(opDefinitionList, err)
	}
	page := resp.Data.Definitions
	if page == nil || page.Nodes == nil {
		if refused := toolutil.GraphQLTopLevelError(opDefinitionList, resp.Errors); refused != nil {
			return DefinitionListOutput{}, refused
		}
		return DefinitionListOutput{}, fmt.Errorf("%s: GitLab answered no page of audit event types and no error", opDefinitionList)
	}
	definitions, nulled := toolutil.NodesAnswered(page.Nodes, gqlDefinition.publish)
	partial, err := toolutil.GraphQLPartialPage(opDefinitionList, resp.Errors, len(definitions), nulled)
	if err != nil {
		return DefinitionListOutput{}, err
	}
	return DefinitionListOutput{Definitions: definitions, Pagination: toolutil.PageInfoToOutput(page.PageInfo), partial: partial}, nil
}

// FormatDefinitionListMarkdown renders a page of audit event types as a
// table. The issue and the merge request that added each are in the
// structured answer.
func FormatDefinitionListMarkdown(out DefinitionListOutput) string {
	if len(out.Definitions) == 0 {
		return toolutil.EmptyMessage("audit event types")
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, "Audit Event Types", len(out.Definitions), toolutil.PaginationOutput{})
	b.WriteString(toolutil.MarkdownTableHeader("Name", "Description", "Category", "Saved", "Streamed", "Added In"))
	for _, d := range out.Definitions {
		b.WriteString(toolutil.MarkdownTableRow(
			toolutil.EscapeMdTableCell(d.Name),
			toolutil.EscapeMdTableCell(d.Description),
			toolutil.EscapeMdTableCell(d.FeatureCategory),
			toolutil.BoolEmoji(d.SavedToDatabase),
			toolutil.BoolEmoji(d.Streamed),
			toolutil.EscapeMdTableCell(d.Milestone),
		))
	}
	toolutil.WriteGraphQLPagination(&b, out.Pagination, len(out.Definitions))
	toolutil.WriteHints(&b,
		toolutil.PartialPageHint(out.partial),
		toolutil.HintAction(actionStreamEventAllowAddGroup, "send a group's streaming destination only the types you name"),
	)
	return b.String()
}

func init() { toolutil.RegisterMarkdown(FormatDefinitionListMarkdown) }
