// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations a GraphQL Orbit failure is reported under.
const (
	orbitStatusOp      = "orbit_status"
	orbitSchemaOp      = "orbit_schema"
	orbitGraphStatusOp = "orbit_graph_status"
)

// queryServiceStatus asks for the health of the Orbit service. GitLab names
// the overall and each component's health state; the document asks for both
// as status, the name StatusOutput has always published them under.
// serviceStatus can be resolved once per request, which this document does.
const queryServiceStatus = `
query OrbitServiceStatus {
  orbit {
    serviceStatus {
      status: state
      version
      components {
        name
        status: state
      }
    }
  }
}
`

// gqlServiceStatus is Query.orbit.serviceStatus as [queryServiceStatus]
// selects it.
type gqlServiceStatus struct {
	Status     string `json:"status"`
	Version    string `json:"version"`
	Components []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"components"`
}

// gqlOrbitServiceStatus is the orbit object of an answer to
// [queryServiceStatus], null when Orbit is not available to the user.
type gqlOrbitServiceStatus struct {
	ServiceStatus *gqlServiceStatus `json:"serviceStatus"`
}

// Status retrieves the health of the Orbit service on GitLab.com.
//
// Source: GitLab's GraphQL API, Query.orbit.serviceStatus, which replaced GET
// /api/v4/orbit/status when gitlab-org/gitlab!265633 removed the route on
// 2026-10-27 (client-go's Orbit.GetStatus still sends that GET). GitLab answers serviceStatus null
// when Orbit is not available on the instance or for the user, which is
// reported as an error naming what Orbit needs, not as an empty status.
func Status(ctx context.Context, client *gitlabclient.Client, input StatusInput) (StatusOutput, error) {
	if err := ctx.Err(); err != nil {
		return StatusOutput{}, err
	}
	if _, _, err := responseFormat(input.ResponseFormat, "response_format"); err != nil {
		return StatusOutput{}, err
	}
	var resp struct {
		Data struct {
			Orbit *gqlOrbitServiceStatus `json:"orbit"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryServiceStatus}, &resp, gl.WithContext(ctx)); err != nil {
		return StatusOutput{}, wrapOrbitErr(orbitStatusOp, err)
	}
	if err := toolutil.GraphQLTopLevelError(orbitStatusOp, resp.Errors); err != nil {
		return StatusOutput{}, err
	}
	if resp.Data.Orbit == nil || resp.Data.Orbit.ServiceStatus == nil {
		return StatusOutput{}, errOrbitUnavailable(orbitStatusOp, "the Orbit service status", orbitUnavailableHint)
	}
	status := resp.Data.Orbit.ServiceStatus
	out := StatusOutput{Status: status.Status, Version: status.Version}
	for _, component := range status.Components {
		out.Components = append(out.Components, StatusComponent{Name: component.Name, Status: component.Status})
	}
	return out, nil
}

// ErrOrbitUnavailable is wrapped by every error an Orbit action returns when
// GitLab answered what it asked with null, which is how GitLab's GraphQL API
// answers a user or a namespace Orbit is not available to. The record
// generator reads it to tell GitLab declining the account from a shape the
// handler could not read.
var ErrOrbitUnavailable = errors.New("orbit is not available to this token")

// errOrbitUnavailable is what an Orbit action answers when GitLab answered
// what it asked with null: Orbit is not available to the token there. It is
// an error rather than an empty answer, since an empty status or schema would
// read as a service with nothing in it.
//
// It is written out rather than passed through [toolutil.WrapErrWithHint],
// which classifies an HTTP failure and would call an answer GitLab gave with
// 200 an unexpected error. hint is what the caller is told to check.
func errOrbitUnavailable(op, what, hint string) error {
	return fmt.Errorf("%s: GitLab answered %s with null: %w. Suggestion: %s", op, what, ErrOrbitUnavailable, hint)
}

// schemaPageSize is the page size of every connection [querySchema] asks for,
// GitLab's maximum. GitLab.com's schema held 33 node kinds, 60 edge kinds, at
// most 44 properties on a node and at most 24 endpoints on an edge on
// 2026-10-29, so one page answers today.
const schemaPageSize = 100

// maxSchemaPages bounds how many requests one [Schema] call sends while it
// follows the node and edge cursors, so an answer whose cursor never ends
// cannot hold the call forever.
const maxSchemaPages = 20

// querySchema asks for one page of the Orbit graph schema's node kinds and of
// its edge kinds, with each node's properties when $withProperties is set.
// GitLab resolves schema once per request, so each page is its own request,
// and a connection already read whole is asked again after its last cursor,
// which GitLab answers with no node. The names the output publishes are asked
// for by alias.
const querySchema = `
query OrbitSchema($nodesAfter: String, $edgesAfter: String, $withProperties: Boolean!) {
  orbit {
    schema {
      nodes(first: 100, after: $nodesAfter) {
        pageInfo {
          hasNextPage
          endCursor
        }
        nodes {
          name
          description
          primary_key: primaryKey
          label_field: labelProperty
          domain {
            name
          }
          display {
            color
            size
          }
          properties(first: 100) @include(if: $withProperties) {
            pageInfo {
              hasNextPage
            }
            nodes {
              name
              data_type: dataType
              nullable
              enum_values: enumValues
              text_searchable: textSearchable
              default_column: defaultColumn
            }
          }
        }
      }
      edges(first: 100, after: $edgesAfter) {
        pageInfo {
          hasNextPage
          endCursor
        }
        nodes {
          name
          description
          variants: endpoints(first: 100) {
            pageInfo {
              hasNextPage
            }
            nodes {
              source {
                name
              }
              target {
                name
              }
            }
          }
        }
      }
    }
  }
}
`

// gqlNestedPageInfo is the page info of a connection nested in a schema
// entry, which is read only to say it was not read whole.
type gqlNestedPageInfo struct {
	HasNextPage bool `json:"hasNextPage"`
}

// gqlSchemaNode is one OrbitSchemaNode as [querySchema] selects it.
type gqlSchemaNode struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	PrimaryKey  string `json:"primary_key"`
	LabelField  string `json:"label_field"`
	Domain      struct {
		Name string `json:"name"`
	} `json:"domain"`
	Display *struct {
		Color string `json:"color"`
		Size  int64  `json:"size"`
	} `json:"display"`
	Properties *struct {
		PageInfo gqlNestedPageInfo `json:"pageInfo"`
		Nodes    []*SchemaProperty `json:"nodes"`
	} `json:"properties"`
}

// gqlSchemaEndpoint is one pair of node kinds an edge kind joins.
type gqlSchemaEndpoint struct {
	Source struct {
		Name string `json:"name"`
	} `json:"source"`
	Target struct {
		Name string `json:"name"`
	} `json:"target"`
}

// gqlSchemaEdge is one OrbitSchemaEdge as [querySchema] selects it.
type gqlSchemaEdge struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Variants    struct {
		PageInfo gqlNestedPageInfo    `json:"pageInfo"`
		Nodes    []*gqlSchemaEndpoint `json:"nodes"`
	} `json:"variants"`
}

// gqlOrbitSchema is the orbit object of an answer to [querySchema], null when
// Orbit is not available to the user.
type gqlOrbitSchema struct {
	Schema *gqlSchema `json:"schema"`
}

// gqlSchemaPage is one answer to [querySchema].
type gqlSchemaPage struct {
	Data struct {
		Orbit *gqlOrbitSchema `json:"orbit"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// Schema retrieves the Orbit graph schema (node kinds, edge kinds, and the
// properties of the node kinds named in expand) from GitLab.com.
//
// Source: GitLab's GraphQL API, Query.orbit.schema, for the structured answer,
// which replaced GET /api/v4/orbit/schema when gitlab-org/gitlab!265633 removed
// the route on 2026-10-27 (client-go's Orbit.GetSchema still sends that GET).
// GraphQL has no compact text rendering, so format=llm is answered by the
// get_graph_schema command of GitLab's Orbit MCP endpoint ([schemaText]), the
// one source of it GitLab offers.
//
// expand keeps the meaning it had on the REST route: without it no property is
// asked for, and with it the properties are asked for and kept on the named
// nodes alone, matched without regard to case.
func Schema(ctx context.Context, client *gitlabclient.Client, input SchemaInput) (SchemaOutput, error) {
	if err := ctx.Err(); err != nil {
		return SchemaOutput{}, err
	}
	format, err := schemaResponseFormat(input)
	if err != nil {
		return SchemaOutput{}, err
	}
	if format != nil && *format == gl.OrbitResponseFormatLLM {
		//gitlab:request alternatives: format llm is answered by get_graph_schema of the Orbit MCP endpoint, and GitLab's GraphQL schema below is not asked
		return schemaText(ctx, client, mcpPath, input.Expand)
	}
	//gitlab:request alternatives: every other format is answered by GitLab's GraphQL schema, its first page on every call, and the MCP endpoint is not asked
	return schemaStructured(ctx, client, input.Expand)
}

// schemaStructured reads the schema through GraphQL, page by page, and
// projects it into [SchemaOutput].
func schemaStructured(ctx context.Context, client *gitlabclient.Client, expand []string) (SchemaOutput, error) {
	withProperties := len(expand) > 0
	page, err := schemaPage(ctx, client, map[string]any{"withProperties": withProperties})
	if err != nil {
		return SchemaOutput{}, err
	}
	var (
		nodes []*gqlSchemaNode
		edges []*gqlSchemaEdge

		nodesAfter, edgesAfter string
	)
	for pages := 1; ; pages++ {
		nodes = append(nodes, toolutil.PageNodes(page.Nodes.Nodes)...)
		edges = append(edges, toolutil.PageNodes(page.Edges.Nodes)...)
		if !page.Nodes.PageInfo.HasNextPage && !page.Edges.PageInfo.HasNextPage {
			return convertSchema(nodes, edges, expand)
		}
		if pages == maxSchemaPages {
			return SchemaOutput{}, toolutil.WrapErr(orbitSchemaOp, fmt.Errorf("the Orbit schema did not end within %d pages of %d", maxSchemaPages, schemaPageSize))
		}
		// A connection read whole is asked again after its last cursor,
		// which GitLab answers with no node, since one request asks for both.
		// That answer carries no cursor either, so the last one seen is kept:
		// without it the next request would read the connection from its start
		// again, repeating its entries and, if it has pages, never ending.
		nodesAfter = cmp.Or(page.Nodes.PageInfo.EndCursor, nodesAfter)
		edgesAfter = cmp.Or(page.Edges.PageInfo.EndCursor, edgesAfter)
		variables := map[string]any{"withProperties": withProperties}
		if nodesAfter != "" {
			variables["nodesAfter"] = nodesAfter
		}
		if edgesAfter != "" {
			variables["edgesAfter"] = edgesAfter
		}
		//gitlab:request optional: a later page is asked only when GitLab says the node or the edge kinds have more than one page holds, which they did not on 2026-10-29
		page, err = schemaPage(ctx, client, variables)
		if err != nil {
			return SchemaOutput{}, err
		}
	}
}

// gqlSchema is Query.orbit.schema as one page of [querySchema] answers it, null
// in place of an entry GitLab could not resolve.
type gqlSchema struct {
	Nodes struct {
		PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
		Nodes    []*gqlSchemaNode                   `json:"nodes"`
	} `json:"nodes"`
	Edges struct {
		PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
		Nodes    []*gqlSchemaEdge                   `json:"nodes"`
	} `json:"edges"`
}

// schemaPage asks GitLab's GraphQL API for one page of the Orbit schema.
func schemaPage(ctx context.Context, client *gitlabclient.Client, variables map[string]any) (*gqlSchema, error) {
	var page gqlSchemaPage
	if _, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: querySchema, Variables: variables}, &page, gl.WithContext(ctx)); err != nil {
		return nil, wrapOrbitErr(orbitSchemaOp, err)
	}
	if err := toolutil.GraphQLTopLevelError(orbitSchemaOp, page.Errors); err != nil {
		return nil, err
	}
	if page.Data.Orbit == nil || page.Data.Orbit.Schema == nil {
		return nil, errOrbitUnavailable(orbitSchemaOp, "the Orbit schema", orbitUnavailableHint)
	}
	return page.Data.Orbit.Schema, nil
}

// errSchemaNested is what [convertSchema] answers for a node's properties or
// an edge's endpoints that one page did not hold: the schema would be
// published without part of an entry, with nothing to say so.
var errSchemaNested = errors.New("holds more entries than one page of the Orbit schema answers")

// convertSchema projects the schema pages into [SchemaOutput]: the nodes with
// the properties of the expanded ones, the domains grouped from each node's
// domain in the order GitLab listed the nodes, and the edges with the pair of
// node kinds each endpoint names. An entry GitLab answered null is left out and
// counted for the card, as is a list that is null itself, since the schema
// would otherwise read as whole.
func convertSchema(nodes []*gqlSchemaNode, edges []*gqlSchemaEdge, expand []string) (SchemaOutput, error) {
	out := SchemaOutput{}
	nulled := toolutil.NullNodes(nodes) + toolutil.NullNodes(edges)
	domainIndex := map[string]int{}
	for _, node := range nodes {
		if node == nil {
			continue
		}
		converted := SchemaNode{
			Name:        node.Name,
			Description: node.Description,
			Domain:      node.Domain.Name,
			PrimaryKey:  node.PrimaryKey,
			LabelField:  node.LabelField,
		}
		if node.Display != nil {
			converted.Display = &SchemaNodeDisplay{Color: node.Display.Color, Size: node.Display.Size}
		}
		if node.Properties != nil && expanded(node.Name, expand) {
			if node.Properties.PageInfo.HasNextPage {
				return SchemaOutput{}, toolutil.WrapErr(orbitSchemaOp, fmt.Errorf("the properties of node %s %w", node.Name, errSchemaNested))
			}
			converted.Properties = toolutil.NestedNodes(node.Properties.Nodes, func(property SchemaProperty) SchemaProperty { return property })
			nulled += toolutil.HiddenNodes(node.Properties.Nodes)
		}
		out.Nodes = append(out.Nodes, converted)
		index, seen := domainIndex[node.Domain.Name]
		if !seen {
			index = len(out.Domains)
			domainIndex[node.Domain.Name] = index
			out.Domains = append(out.Domains, SchemaDomain{Name: node.Domain.Name})
		}
		out.Domains[index].NodeNames = append(out.Domains[index].NodeNames, node.Name)
	}
	for _, edge := range edges {
		if edge == nil {
			continue
		}
		if edge.Variants.PageInfo.HasNextPage {
			return SchemaOutput{}, toolutil.WrapErr(orbitSchemaOp, fmt.Errorf("the endpoints of edge %s %w", edge.Name, errSchemaNested))
		}
		nulled += toolutil.HiddenNodes(edge.Variants.Nodes)
		out.Edges = append(out.Edges, SchemaEdge{
			Name:        edge.Name,
			Description: edge.Description,
			Variants:    toolutil.NestedNodes(edge.Variants.Nodes, gqlSchemaEndpoint.variant),
		})
	}
	out.partial = toolutil.GraphQLNullEntries(orbitSchemaOp, "the schema's entries", nulled)
	return out, nil
}

// variant converts the pair of node kinds.
func (e gqlSchemaEndpoint) variant() SchemaEdgeVariant {
	return SchemaEdgeVariant{SourceType: e.Source.Name, TargetType: e.Target.Name}
}

// expanded reports whether a node kind is one of those expand names, ignoring
// case, since a caller writes a label the way a query does and GitLab's are
// capitalized.
func expanded(name string, expand []string) bool {
	for _, wanted := range expand {
		if strings.EqualFold(strings.TrimSpace(wanted), name) {
			return true
		}
	}
	return false
}

// The three documents [GraphStatus] asks a namespace's index with, one per way
// of naming it. Each reads the same selection of the Orbit namespace, under
// the names GraphStatusOutput publishes, written out in each rather than as a
// fragment, so each document is whole where it is sent and the audits that
// read documents judge every one with its decoder. indexingStatus and
// itemCounts.areas are not asked: they carry what indexing and
// itemCounts.domains do under GitLab's older and newer names.
//
// access and trial are asked in every document: since Orbit's general
// availability on 2026-10-29 they decide whether GitLab.com serves the index
// at all, and they are why indexing and itemCounts are null for a top-level
// group without access. GitLab answers them for a top-level group alone and
// null for a subgroup and a project, whose OrbitNamespace is the same type
// (measured 2026-10-29 for jmrp-oss, its subgroup orbit-fixtures and the
// project kg-fixtures under it). access.trial is not asked: it is the trial
// OrbitNamespace.trial carries, which GitLab answered identically. GitLab
// resolves either for at most 10 groups a request, and a document here names
// one.

// queryGraphStatusByPath asks for the Orbit index of a full path, which names
// a group or a project; GitLab answers the other root null.
const queryGraphStatusByPath = `
query OrbitGraphStatusByPath($fullPath: ID!) {
  group(fullPath: $fullPath) {
    orbit {
      enabled
      enabled_at: enabledAt
      access {
        state
        reason
        turn_on_denial_reason: turnOnDenialReason
      }
      trial {
        state
        expires_on: expiresOn
        credits {
          remaining
          total
        }
        offer {
          duration_days: durationDays
          initial_credits: initialCredits
        }
      }
      indexing {
        state
        last_completed_at: lastCompletedAt
        projects {
          indexed
          total_known: totalKnown
          gaps
          not_indexed: notIndexed
          total
        }
        areas {
          name
          state
        }
      }
      itemCounts {
        domains {
          name
          items: entities {
            name
            count
          }
        }
      }
    }
  }
  project(fullPath: $fullPath) {
    orbit {
      enabled
      enabled_at: enabledAt
      access {
        state
        reason
        turn_on_denial_reason: turnOnDenialReason
      }
      trial {
        state
        expires_on: expiresOn
        credits {
          remaining
          total
        }
        offer {
          duration_days: durationDays
          initial_credits: initialCredits
        }
      }
      indexing {
        state
        last_completed_at: lastCompletedAt
        projects {
          indexed
          total_known: totalKnown
          gaps
          not_indexed: notIndexed
          total
        }
        areas {
          name
          state
        }
      }
      itemCounts {
        domains {
          name
          items: entities {
            name
            count
          }
        }
      }
    }
  }
}
`

// queryGraphStatusByGroupID asks for the Orbit index of a group by its global
// ID.
const queryGraphStatusByGroupID = `
query OrbitGraphStatusByGroupID($ids: [ID!]) {
  groups(ids: $ids, first: 1) {
    nodes {
      orbit {
        enabled
        enabled_at: enabledAt
        access {
          state
          reason
          turn_on_denial_reason: turnOnDenialReason
        }
        trial {
          state
          expires_on: expiresOn
          credits {
            remaining
            total
          }
          offer {
            duration_days: durationDays
            initial_credits: initialCredits
          }
        }
        indexing {
          state
          last_completed_at: lastCompletedAt
          projects {
            indexed
            total_known: totalKnown
            gaps
            not_indexed: notIndexed
            total
          }
          areas {
            name
            state
          }
        }
        itemCounts {
          domains {
            name
            items: entities {
              name
              count
            }
          }
        }
      }
    }
  }
}
`

// queryGraphStatusByProjectID asks for the Orbit index of a project by its
// global ID.
const queryGraphStatusByProjectID = `
query OrbitGraphStatusByProjectID($ids: [ID!]) {
  projects(ids: $ids, first: 1) {
    nodes {
      orbit {
        enabled
        enabled_at: enabledAt
        access {
          state
          reason
          turn_on_denial_reason: turnOnDenialReason
        }
        trial {
          state
          expires_on: expiresOn
          credits {
            remaining
            total
          }
          offer {
            duration_days: durationDays
            initial_credits: initialCredits
          }
        }
        indexing {
          state
          last_completed_at: lastCompletedAt
          projects {
            indexed
            total_known: totalKnown
            gaps
            not_indexed: notIndexed
            total
          }
          areas {
            name
            state
          }
        }
        itemCounts {
          domains {
            name
            items: entities {
              name
              count
            }
          }
        }
      }
    }
  }
}
`

// gqlGraphStatus is an OrbitNamespace as the graph status documents select it.
// access and trial are asked under the names the output publishes, so they
// decode into the output's own types.
type gqlGraphStatus struct {
	Enabled   *bool              `json:"enabled"`
	EnabledAt string             `json:"enabled_at"`
	Access    *GraphStatusAccess `json:"access"`
	Trial     *GraphStatusTrial  `json:"trial"`
	Indexing  *struct {
		State           string               `json:"state"`
		LastCompletedAt string               `json:"last_completed_at"`
		Projects        *GraphStatusProjects `json:"projects"`
		Areas           []GraphStatusArea    `json:"areas"`
	} `json:"indexing"`
	ItemCounts *struct {
		Domains []struct {
			Name  string `json:"name"`
			Items []struct {
				Name  string `json:"name"`
				Count string `json:"count"`
			} `json:"items"`
		} `json:"domains"`
	} `json:"itemCounts"`
}

// gqlOrbitHolder is a group or project as the graph status documents select
// it: its Orbit namespace alone.
type gqlOrbitHolder struct {
	Orbit *gqlGraphStatus `json:"orbit"`
}

// GraphStatus retrieves the Orbit indexing status of one group or project on
// GitLab.com.
//
// Source: GitLab's GraphQL API, Group.orbit and Project.orbit, which replaced
// GET /api/v4/orbit/graph_status when gitlab-org/gitlab!264745 removed the
// route on 2026-10-28 (issue 1516; client-go's Orbit.GetGraphStatus still
// sends that GET). Exactly one of namespace_id, project_id or full_path is
// set: a full path is asked as both a group and a project, and an ID as the
// global ID of the one it names.
//
// GitLab answers indexing and itemCounts null when Orbit is not available to
// the token there, is off for the top-level group, or the token is below the
// Reporter role. For a top-level group it answers the group's Orbit access and
// trial beside them to a token with the Owner role there, which say why, so
// that answer is published with the index absent rather than refused: since
// Orbit's general availability a group without access is the common case, and
// its access state is the answer a caller needs. A subgroup or a project
// carries no access (GitLab answers it null there, and so for a token below
// Owner), so an index answered null with nothing beside it is reported as an
// error naming what Orbit needs and that the top-level group reports its
// access to an Owner.
func GraphStatus(ctx context.Context, client *gitlabclient.Client, input GraphStatusInput) (GraphStatusOutput, error) {
	if err := ctx.Err(); err != nil {
		return GraphStatusOutput{}, err
	}
	fullPath, err := graphStatusScope(input)
	if err != nil {
		return GraphStatusOutput{}, err
	}
	holder, scope, err := graphStatusHolder(ctx, client, input, fullPath)
	if err != nil {
		return GraphStatusOutput{}, err
	}
	if holder == nil {
		return GraphStatusOutput{}, fmt.Errorf("%s: GitLab answered no %s visible to this token. Suggestion: check the ID or full path, and that the token can read the group or project", orbitGraphStatusOp, scope)
	}
	status := holder.Orbit
	if status == nil || (status.Indexing == nil && status.ItemCounts == nil && status.Access == nil) {
		return GraphStatusOutput{}, errOrbitUnavailable(orbitGraphStatusOp, "the indexing status of "+scope, graphStatusUnavailableHint)
	}
	return convertGraphStatus(status), nil
}

// graphStatusUnavailableHint follows a group or project whose Orbit index
// GitLab answered null with no access state beside it: a subgroup or a project,
// whose access GitLab answers null, or a token that cannot read the group's
// Orbit setting, which takes the Owner role (read_orbit_setting). It is
// [orbitUnavailableHint] and where the reason is read, written as one literal
// for the reason [queryRefusedHint] gives.
const graphStatusUnavailableHint = "GitLab.com serves Orbit only to a token that can read a top-level group with Orbit access and Orbit turned on; check the group's Orbit settings and access. orbit.graph_status with the top-level group's full_path reports its Orbit access and trial to a token with the Owner role there"

// graphStatusAnswered classifies a sent graph status request: the HTTP
// failure, then the top-level GraphQL errors.
func graphStatusAnswered(err error, responseErrors []toolutil.GraphQLError) error {
	if err != nil {
		return wrapOrbitErr(orbitGraphStatusOp, err)
	}
	return toolutil.GraphQLTopLevelError(orbitGraphStatusOp, responseErrors)
}

// graphStatusHolder asks the graph status document that matches how the input
// names its scope, a group ID, a project ID or else a full path, and returns
// what GitLab answered with the scope as an error names it.
//
// It is a chain of early returns rather than a tagless switch because a case
// expression carries no statement counter, so gremlins reads its mutants as
// unreached and never runs them, whatever the tests do.
func graphStatusHolder(ctx context.Context, client *gitlabclient.Client, input GraphStatusInput, fullPath string) (*gqlOrbitHolder, string, error) {
	if input.NamespaceID > 0 {
		holder, err := graphStatusByGroupID(ctx, client, input.NamespaceID)
		return holder, "group " + strconv.FormatInt(input.NamespaceID, 10), err
	}
	if input.ProjectID > 0 {
		holder, err := graphStatusByProjectID(ctx, client, input.ProjectID)
		return holder, "project " + strconv.FormatInt(input.ProjectID, 10), err
	}
	holder, err := graphStatusByPath(ctx, client, fullPath)
	return holder, "group or project " + fullPath, err
}

// graphStatusByPath asks for the Orbit index of a full path, and returns the
// group or the project GitLab answered, or nil for neither.
func graphStatusByPath(ctx context.Context, client *gitlabclient.Client, fullPath string) (*gqlOrbitHolder, error) {
	var resp struct {
		Data struct {
			Group   *gqlOrbitHolder `json:"group"`
			Project *gqlOrbitHolder `json:"project"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryGraphStatusByPath, Variables: map[string]any{"fullPath": fullPath}}, &resp, gl.WithContext(ctx))
	if err := graphStatusAnswered(sendErr, resp.Errors); err != nil {
		return nil, err
	}
	if resp.Data.Group != nil {
		return resp.Data.Group, nil
	}
	return resp.Data.Project, nil
}

// graphStatusByGroupID asks for the Orbit index of a group by its global ID.
func graphStatusByGroupID(ctx context.Context, client *gitlabclient.Client, id int64) (*gqlOrbitHolder, error) {
	var resp struct {
		Data struct {
			Groups *gqlHolderList `json:"groups"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	ids := []string{"gid://gitlab/Group/" + strconv.FormatInt(id, 10)}
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryGraphStatusByGroupID, Variables: map[string]any{"ids": ids}}, &resp, gl.WithContext(ctx))
	if err := graphStatusAnswered(sendErr, resp.Errors); err != nil {
		return nil, err
	}
	return resp.Data.Groups.first(), nil
}

// graphStatusByProjectID asks for the Orbit index of a project by its global
// ID.
func graphStatusByProjectID(ctx context.Context, client *gitlabclient.Client, id int64) (*gqlOrbitHolder, error) {
	var resp struct {
		Data struct {
			Projects *gqlHolderList `json:"projects"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	ids := []string{"gid://gitlab/Project/" + strconv.FormatInt(id, 10)}
	_, sendErr := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: queryGraphStatusByProjectID, Variables: map[string]any{"ids": ids}}, &resp, gl.WithContext(ctx))
	if err := graphStatusAnswered(sendErr, resp.Errors); err != nil {
		return nil, err
	}
	return resp.Data.Projects.first(), nil
}

// gqlHolderList is the connection groups(ids:) and projects(ids:) answer.
type gqlHolderList struct {
	Nodes []*gqlOrbitHolder `json:"nodes"`
}

// first returns the list's first node, or nil for an absent or empty list and
// for a node GitLab answered null.
func (l *gqlHolderList) first() *gqlOrbitHolder {
	if l == nil || len(l.Nodes) == 0 {
		return nil
	}
	return l.Nodes[0]
}

// graphStatusScope validates that exactly one of namespace_id, project_id, or
// full_path is set, and that the response format is one the REST route took,
// and returns the full path trimmed.
func graphStatusScope(input GraphStatusInput) (string, error) {
	if input.NamespaceID < 0 {
		return "", errors.New("namespace_id must not be negative")
	}
	if input.ProjectID < 0 {
		return "", errors.New("project_id must not be negative")
	}
	if _, _, err := responseFormat(input.ResponseFormat, "response_format"); err != nil {
		return "", err
	}
	scopeCount := 0
	if input.NamespaceID > 0 {
		scopeCount++
	}
	if input.ProjectID > 0 {
		scopeCount++
	}
	fullPath := strings.TrimSpace(input.FullPath)
	if fullPath != "" {
		scopeCount++
	}
	if scopeCount != 1 {
		return "", errors.New("set exactly one of namespace_id, project_id, or full_path")
	}
	return fullPath, nil
}

// convertGraphStatus projects an Orbit namespace into [GraphStatusOutput]: the
// access and trial as GitLab answered them, the project counts where the output
// has always published them, at the top, and each entity count, which GitLab's
// GraphQL API spells as a BigInt string, as a number.
func convertGraphStatus(status *gqlGraphStatus) GraphStatusOutput {
	out := GraphStatusOutput{Enabled: status.Enabled, EnabledAt: status.EnabledAt, Access: status.Access, Trial: status.Trial}
	if status.Indexing != nil {
		out.Projects = status.Indexing.Projects
		out.Indexing = &GraphStatusIndexing{
			State:           status.Indexing.State,
			LastCompletedAt: status.Indexing.LastCompletedAt,
			Areas:           status.Indexing.Areas,
		}
	}
	if status.ItemCounts != nil {
		for _, domain := range status.ItemCounts.Domains {
			converted := GraphStatusDomain{Name: domain.Name}
			for _, item := range domain.Items {
				converted.Items = append(converted.Items, GraphStatusDomainItem{Name: item.Name, Count: toolutil.GraphQLNumber(item.Count)})
			}
			out.Domains = append(out.Domains, converted)
		}
	}
	return out
}
