// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package geo

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// proxyGraphQLPathFormat is the route geo.proxy_graphql sends. The site this
// server talks to forwards the body, as it was sent, to the GraphQL endpoint
// of the Geo site the one segment names (ee/lib/ee/api/geo.rb, resource
// node_proxy), which is how GitLab's own Geo admin pages read the registries
// only a secondary holds.
const proxyGraphQLPathFormat = "geo/node_proxy/%d/graphql"

// proxyGraphQLOperation prefixes every error the action returns.
const proxyGraphQLOperation = "query geo site graphql"

// ProxyGraphQLInput names the Geo site whose GraphQL endpoint answers and the
// query it runs.
type ProxyGraphQLInput struct {
	ID            int64          `json:"id"                       jsonschema:"Numeric ID of the Geo site whose GraphQL endpoint answers the query,required"`
	Query         string         `json:"query"                    jsonschema:"GraphQL document the site runs, read-only: a document that defines a mutation or a subscription is refused before anything is sent,required"`
	Variables     map[string]any `json:"variables,omitempty"      jsonschema:"Values of the variables the document declares, keyed by name without the dollar sign"`
	OperationName string         `json:"operation_name,omitempty" jsonschema:"Name of the operation to run when the document defines more than one"`
}

// ProxyGraphQLOutput is what the Geo site's GraphQL endpoint answered, passed
// back by the site that forwarded the query: the data the query selected and
// the errors GraphQL reported, either of which may be absent.
type ProxyGraphQLOutput struct {
	toolutil.HintableOutput
	Data   map[string]any      `json:"data,omitempty"`
	Errors []ProxyGraphQLError `json:"errors,omitempty"`

	// siteID is the site the query was forwarded to, for the card's heading.
	// Unexported, because GitLab's answer does not carry it.
	siteID int64
}

// ProxyGraphQLError is one entry of a GraphQL answer's errors list.
type ProxyGraphQLError struct {
	Message    string                 `json:"message"`
	Locations  []ProxyGraphQLLocation `json:"locations,omitempty"`
	Path       []any                  `json:"path,omitempty"`
	Extensions map[string]any         `json:"extensions,omitempty"`
}

// ProxyGraphQLLocation is where in the document a GraphQL error points.
type ProxyGraphQLLocation struct {
	Line   int64 `json:"line"`
	Column int64 `json:"column"`
}

// proxyGraphQLRequest is the body sent, the shape GitLab's GraphqlController
// reads: query, variables and operationName, the last in GraphQL's own
// spelling.
type proxyGraphQLRequest struct {
	Query         string         `json:"query"`
	Variables     map[string]any `json:"variables,omitempty"`
	OperationName string         `json:"operationName,omitempty"`
}

// proxyGraphQLResponse decodes the GraphQL answer GitLab passes back.
type proxyGraphQLResponse struct {
	Data   map[string]any      `json:"data"`
	Errors []ProxyGraphQLError `json:"errors"`
}

// ProxyGraphQL runs a read-only GraphQL query on another Geo site through the
// site this server talks to. client-go has no method for the route, so the
// request is built here.
//
// The site runs the document under the caller's identity and GitLab forwards
// it as it was sent, so a mutation would run there too. The permission GitLab
// checks for the route is read_geo_node, and this action is published as a
// read, so a document that defines a mutation or a subscription is refused
// before anything is sent.
func ProxyGraphQL(ctx context.Context, client *gitlabclient.Client, in ProxyGraphQLInput) (ProxyGraphQLOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProxyGraphQLOutput{}, err
	}
	if in.ID == 0 {
		return ProxyGraphQLOutput{}, toolutil.ErrFieldRequired("id")
	}
	if strings.TrimSpace(in.Query) == "" {
		return ProxyGraphQLOutput{}, toolutil.ErrFieldRequired("query")
	}
	if kind, refused := writingOperation(in.Query); refused {
		return ProxyGraphQLOutput{}, fmt.Errorf("%s: the document defines a %s operation, and this action runs queries only. Send the query on its own", proxyGraphQLOperation, kind)
	}

	body := proxyGraphQLRequest{Query: in.Query, Variables: in.Variables, OperationName: in.OperationName}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(proxyGraphQLPathFormat, in.ID), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ProxyGraphQLOutput{}, toolutil.WrapErr(proxyGraphQLOperation, err)
	}
	var answer proxyGraphQLResponse
	if _, err = client.GL().Do(req, &answer); err != nil {
		return ProxyGraphQLOutput{}, proxyGraphQLRefusal(err)
	}
	return ProxyGraphQLOutput{Data: answer.Data, Errors: answer.Errors, siteID: in.ID}, nil
}

// proxyGraphQLRefusal wraps what GitLab refused the forwarded query with. The
// route answers 500 for every way the forwarding itself can fail (the site is
// unreachable, it refused the request, or this site cannot sign one), and 404
// for an ID no Geo site has.
func proxyGraphQLRefusal(err error) error {
	switch {
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(proxyGraphQLOperation, err,
			"querying a Geo site's GraphQL endpoint requires an administrator's token, with admin mode on where the instance enforces it")
	case toolutil.IsHTTPStatus(err, http.StatusInternalServerError):
		return toolutil.WrapErrWithHint(proxyGraphQLOperation, err,
			"GitLab could not forward the query to that site: check the site is enabled and its internal_url reachable from this one, and read its health with geo.get_status")
	}
	return toolutil.WrapErrWithStatusHint(proxyGraphQLOperation, err, http.StatusNotFound,
		"verify id with geo.list")
}

// writingOperation reports the first operation of the document that is not a
// read, a mutation or a subscription, and whether there is one.
func writingOperation(document string) (string, bool) {
	for _, kind := range definitionKinds(document) {
		if kind == "mutation" || kind == "subscription" {
			return kind, true
		}
	}
	return "", false
}

// definitionKinds lists the keyword that opens each top-level definition of a
// GraphQL document, in order, with "query" for a bare selection set: query,
// mutation, subscription or fragment in a document GitLab would run.
//
// It is a lexer and not a parser, and it reads only as far as GraphQL's
// lexical grammar needs to find where a definition starts: comments and
// strings are skipped, block strings included, so a keyword inside either is
// not read as one, and nesting is counted across braces, parentheses and
// brackets, so a name inside a selection set, an argument list or a default
// value is not read as one either. A definition starts at the beginning of
// the document and after the brace that closes a top-level selection set,
// which is how every executable definition ends. A document it cannot read
// to the end, an unterminated block string for one, is one GitLab refuses as
// a syntax error, so nothing in it runs whatever this answers.
func definitionKinds(document string) []string {
	l := definitionLexer{expectDefinition: true}
	for i := 0; i < len(document); {
		c := document[i]
		switch {
		case c == '#':
			i = skipComment(document, i)
		case c == '"':
			i = skipString(document, i)
		case c == '{' || c == '(' || c == '[':
			l.open(c)
			i++
		case c == '}' || c == ')' || c == ']':
			l.close(c)
			i++
		case isNameStart(c):
			start := i
			for i < len(document) && isNameContinue(document[i]) {
				i++
			}
			l.name(document[start:i])
		default:
			i++
		}
	}
	return l.kinds
}

// definitionLexer is the state [definitionKinds] carries between tokens: the
// kinds read so far, how deep the current token is nested, and whether the
// next top-level token starts a definition.
type definitionLexer struct {
	kinds            []string
	depth            int
	expectDefinition bool
}

// open takes an opening brace, parenthesis or bracket. A brace that starts a
// definition is a bare selection set, which GraphQL reads as a query.
func (l *definitionLexer) open(c byte) {
	if l.depth == 0 && l.expectDefinition && c == '{' {
		l.kinds = append(l.kinds, "query")
		l.expectDefinition = false
	}
	l.depth++
}

// close takes a closing brace, parenthesis or bracket. The brace that closes
// a top-level selection set ends its definition, so the next top-level token
// starts one. A closer with nothing open is GitLab's syntax error to report.
func (l *definitionLexer) close(c byte) {
	if l.depth > 0 {
		l.depth--
	}
	if l.depth == 0 && c == '}' {
		l.expectDefinition = true
	}
}

// name takes a name, which is a definition's keyword when it starts one.
func (l *definitionLexer) name(name string) {
	if l.depth == 0 && l.expectDefinition {
		l.kinds = append(l.kinds, name)
		l.expectDefinition = false
	}
}

// skipComment returns the index just past the comment that starts at i, which
// runs to the end of its line.
func skipComment(document string, i int) int {
	for i < len(document) && document[i] != '\n' && document[i] != '\r' {
		i++
	}
	return i
}

// skipString returns the index just past the string that starts at i: a
// block string ends at the next unescaped triple quote, and an ordinary one at
// the next unescaped quote or, unterminated, at the end of its line, since a
// line terminator cannot appear in one.
func skipString(document string, i int) int {
	if strings.HasPrefix(document[i:], `"""`) {
		j := i + 3
		for j < len(document) {
			switch {
			case strings.HasPrefix(document[j:], `\"""`):
				j += 4
			case strings.HasPrefix(document[j:], `"""`):
				return j + 3
			default:
				j++
			}
		}
		return len(document)
	}
	j := i + 1
	for j < len(document) {
		switch document[j] {
		case '\\':
			j += 2
			continue
		case '"':
			return j + 1
		case '\n', '\r':
			return j
		}
		j++
	}
	return len(document)
}

// isNameStart reports whether c can open a GraphQL name.
func isNameStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// isNameContinue reports whether c can continue a GraphQL name.
func isNameContinue(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}
