// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operation labels of the GLQL errors.
const (
	opGLQL       = "search_glql"
	opGLQLSchema = "search_glql_schema"
)

// The two GLQL routes, POST /glql and GET /glql/schema, relative to the API
// root. client-go has a method for neither, so both are sent through
// NewRequest.
const (
	glqlPath       = "glql"
	glqlSchemaPath = "glql/schema"
)

// maxGLQLYAMLBytes is the largest glql_yaml GitLab accepts, in bytes
// (Analytics::Glql::ParserService, documented as 10,000 bytes). A longer one
// is refused here, naming the limit, rather than sent to be refused with a
// 400 that says only that the input exceeds a maximum size.
const maxGLQLYAMLBytes = 10000

// GLQLInput is a GLQL query, POST /glql: the query with its optional YAML
// configuration, and the cursor of the page to read.
type GLQLInput struct {
	GLQLYAML string `json:"glql_yaml"       jsonschema:"The GLQL query, either the bare query (for example: project = \"group/project\" AND type = Issue AND state = opened) or YAML with a query key and optional fields, group, project, limit (1 to 100, default 100), sort and mode keys. At most 10000 bytes,required"`
	After    string `json:"after,omitempty" jsonschema:"Cursor of the next page: the data.pageInfo.endCursor of the previous answer to the same glql_yaml. Only forward pagination exists"`
}

// glqlRequest is the body of POST /glql, which NewRequest encodes as JSON.
// after is left out when it is empty, so a first page sends no cursor.
type glqlRequest struct {
	GLQLYAML string `json:"glql_yaml"`
	After    string `json:"after,omitempty"`
}

// GLQLPageInfo is the page a GLQL answer covers, API::Entities::Glql::PageInfo,
// under the keys GitLab writes it with.
type GLQLPageInfo struct {
	EndCursor       string `json:"endCursor"       jsonschema:"Cursor of the last item, the after of the next page"`
	HasNextPage     bool   `json:"hasNextPage"     jsonschema:"Whether more items follow this page"`
	HasPreviousPage bool   `json:"hasPreviousPage" jsonschema:"Whether items precede this page"`
	StartCursor     string `json:"startCursor"     jsonschema:"Cursor of the first item"`
}

// GLQLData is what a GLQL query found, API::Entities::Glql::Data. A node is
// an object whose keys are the fields the query displays, in the shape the
// GraphQL API answers them, so it is kept as GitLab sent it. The nodes are
// typed as any rather than as objects so that the published schema holds
// whatever GitLab sends, a null node included.
type GLQLData struct {
	Count    int64        `json:"count"    jsonschema:"Number of items the query matched, across every page"`
	Nodes    []any        `json:"nodes"    jsonschema:"The items of this page, each an object keyed by the field keys listed in fields"`
	PageInfo GLQLPageInfo `json:"pageInfo"`
}

// GLQLField describes one field of a GLQL answer, API::Entities::Glql::Field.
type GLQLField struct {
	Key        string         `json:"key"                  jsonschema:"Key of the field in every node"`
	Label      string         `json:"label"                jsonschema:"Human-readable name of the field"`
	Name       string         `json:"name"                 jsonschema:"Common name that unifies similar fields (created and createdAt are both createdAt), or for an aliased parameterized field the generated response key"`
	Field      string         `json:"field"                jsonschema:"Base field name: the underlying field of an aliased parameterized field, otherwise the key"`
	Type       string         `json:"type,omitempty"       jsonschema:"dimension or metric for an analytics mode field, absent otherwise"`
	Parameters map[string]any `json:"parameters,omitempty" jsonschema:"Resolved parameters of a parameterized field, absent otherwise"`
}

// GLQLOutput is the answer of a GLQL query, API::Entities::Glql::Result,
// under the keys GitLab writes it with.
type GLQLOutput struct {
	toolutil.HintableOutput
	Data    GLQLData    `json:"data"`
	Error   string      `json:"error,omitempty" jsonschema:"Why the query failed, when it did"`
	Fields  []GLQLField `json:"fields"          jsonschema:"The fields each node carries, in the order the query displays them"`
	Success bool        `json:"success"`
}

// GLQL runs a GLQL query, POST /glql. GitLab calls the POST a read-only
// operation and grants it to a read_api token.
func GLQL(ctx context.Context, client *gitlabclient.Client, input GLQLInput) (GLQLOutput, error) {
	if err := ctx.Err(); err != nil {
		return GLQLOutput{}, err
	}
	if strings.TrimSpace(input.GLQLYAML) == "" {
		return GLQLOutput{}, toolutil.ErrFieldRequired("glql_yaml")
	}
	if size := len(input.GLQLYAML); size > maxGLQLYAMLBytes {
		return GLQLOutput{}, fmt.Errorf("glql_yaml is %d bytes and GitLab accepts at most %d: shorten the query or its configuration", size, maxGLQLYAMLBytes)
	}
	var out GLQLOutput
	if err := rawPost(ctx, client, glqlPath, glqlRequest(input), &out); err != nil {
		return GLQLOutput{}, wrapGLQLError(err)
	}
	if out.Data.Nodes == nil {
		// A query that matched nothing is published as an empty list rather
		// than as null.
		out.Data.Nodes = []any{}
	}
	if out.Fields == nil {
		out.Fields = []GLQLField{}
	}
	return out, nil
}

// wrapGLQLError names the correction each refusal of POST /glql points at:
// GitLab answers a query it cannot parse, a project or group that does not
// exist or that the caller cannot read, and a field the source lacks, all
// with 400, and a query blocked after repeated timeouts with 429.
func wrapGLQLError(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(opGLQL, err,
			"check the query against the sources, fields and operators search.glql_schema lists, and the project or group path it names")
	case toolutil.IsHTTPStatus(err, http.StatusTooManyRequests):
		return toolutil.WrapErrWithHint(opGLQL, err,
			"GitLab blocks a query that timed out repeatedly for a while: narrow it with a project, group or filter, or retry later")
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opGLQL, err,
			"the token must be able to read the project or group the query names")
	}
	return toolutil.WrapErrWithStatusHint(opGLQL, err, http.StatusNotFound,
		"GitLab serves the GLQL API from release 18.7 on")
}

// GLQLSchemaInput takes nothing: GET /glql/schema has no parameters and
// answers the same document to every caller.
type GLQLSchemaInput struct{}

// GLQLSchemaOperator is one comparison operator of GLQL.
type GLQLSchemaOperator struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	Label  string `json:"label"`
}

// GLQLSchemaValueKind is one kind of value a filter accepts.
type GLQLSchemaValueKind struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// GLQLSchemaReferenceType is one reference prefix of GLQL, such as ~ for a
// label.
type GLQLSchemaReferenceType struct {
	Name    string `json:"name"`
	Symbol  string `json:"symbol"`
	Example string `json:"example"`
}

// GLQLSchemaFunction is one function of GLQL. Its arguments are kept as
// GitLab sent them, since the gem that writes them adds keys between releases.
type GLQLSchemaFunction struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"        jsonschema:"value for use in a query, field for use in fields"`
	Description string `json:"description"`
	Args        []any  `json:"args"        jsonschema:"The arguments, each an object with its name, kind, an example and whether it is optional"`
	Returns     string `json:"returns"`
}

// GLQLSchemaMetricRange is how many metrics a display type's selection takes.
type GLQLSchemaMetricRange struct {
	Min int64  `json:"min"`
	Max *int64 `json:"max,omitempty" jsonschema:"Absent for no limit"`
}

// GLQLSchemaSelection is one combination of dimensions and metrics a display
// type accepts.
type GLQLSchemaSelection struct {
	Dimensions int64                 `json:"dimensions"`
	Metrics    GLQLSchemaMetricRange `json:"metrics"`
}

// GLQLSchemaDisplayType is one way a query can be rendered.
type GLQLSchemaDisplayType struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Selections  []GLQLSchemaSelection `json:"selections,omitempty" jsonschema:"The combinations of dimensions and metrics the type accepts, present only for a type that aggregates and so needs mode: analytics"`
}

// GLQLSchemaSource is one data source of GLQL. Its modes are kept as GitLab
// sent them: each carries the filter, display and sort fields of one query
// mode, and the gem that writes them adds keys between releases.
type GLQLSchemaSource struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Modes []any  `json:"modes" jsonschema:"The query modes the source supports, each with its mode (Standard or Analytics), allowed_scopes, multi_scope, filter_fields, sort_fields and either display_fields or dimensions and metrics"`
}

// GLQLSchemaOutput is the GLQL schema, GET /glql/schema.
type GLQLSchemaOutput struct {
	toolutil.HintableOutput
	Sources        []GLQLSchemaSource        `json:"sources"`
	Operators      []GLQLSchemaOperator      `json:"operators"`
	ValueKinds     []GLQLSchemaValueKind     `json:"value_kinds"`
	ReferenceTypes []GLQLSchemaReferenceType `json:"reference_types"`
	Functions      []GLQLSchemaFunction      `json:"functions"`
	DisplayTypes   []GLQLSchemaDisplayType   `json:"display_types"`
	Version        string                    `json:"version" jsonschema:"Version of the GLQL gem the document was shipped in"`
}

// GLQLSchema reads the GLQL schema, GET /glql/schema: the data sources a
// query can read with their fields, and the operators, value kinds,
// references, functions and display types of the language.
func GLQLSchema(ctx context.Context, client *gitlabclient.Client, _ GLQLSchemaInput) (GLQLSchemaOutput, error) {
	if err := ctx.Err(); err != nil {
		return GLQLSchemaOutput{}, err
	}
	var out GLQLSchemaOutput
	if err := rawGet(ctx, client, glqlSchemaPath, nil, &out); err != nil {
		return GLQLSchemaOutput{}, toolutil.WrapErrWithStatusHint(opGLQLSchema, err, http.StatusNotFound,
			"GitLab serves the GLQL schema from release 19.3 on")
	}
	return out, nil
}

// rawPost sends a POST of path with body encoded as JSON, and decodes the
// answer into out. It is the request the GLQL query builds itself, since
// client-go has no method for the route. It takes the path rather than
// naming the route, as the raw helpers of the other packages do, so the one
// way NewRequest refuses it, a path url.PathUnescape cannot read, can be
// driven by a test: no caller passes anything but a constant.
func rawPost(ctx context.Context, client *gitlabclient.Client, path string, body, out any) error {
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, out)
	return err
}

// rawGet sends a GET of path with opt as its query, and decodes the answer
// into out. It is the request the GLQL schema read and the semantic code
// search build themselves, since client-go has a method for neither route,
// and it takes the path for the reason [rawPost] does.
func rawGet(ctx context.Context, client *gitlabclient.Client, path string, opt, out any) error {
	req, err := client.GL().NewRequest(http.MethodGet, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return err
	}
	_, err = client.GL().Do(req, out)
	return err
}
