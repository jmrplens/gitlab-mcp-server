// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The rule that every array a served tool input schema carries describes its
// elements.

package main

import (
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// servedArrayCategory is the category of a tool whose served input schema
// carries an array that does not describe its elements.
const servedArrayCategory = "input-schema-array"

// auditItemlessArrays flags every tool whose served input schema carries,
// anywhere, an array with no items object ([toolutil.ItemlessArrays]). The
// function calling of OpenAI and of Gemini refuses the whole request for one,
// so every request of a client that passes the schemas it lists to either
// fails while one tool carries such an array.
func auditItemlessArrays(tls []*mcp.Tool, kind string) []violation {
	var vs []violation
	for _, t := range tls {
		if found := toolutil.ItemlessArrays(t.InputSchema); len(found) > 0 {
			vs = append(vs, violation{
				t.Name, servedArrayCategory,
				fmt.Sprintf("%s tool inputSchema carries an array with no items at %s, which OpenAI and Gemini refuse for the whole request", kind, strings.Join(found, ", ")),
			})
		}
	}
	return vs
}

// auditOtherSurfacesItemlessArrays applies [auditItemlessArrays] to the
// listings [listOtherSurfaces] returns, in its order, but for the meta
// surface's compact mode. That mode reduces every property of an action's
// definition to its type and says what a list holds only where its elements
// have an enum, so any other of its arrays is without items, whichever action
// it belongs to.
func auditOtherSurfacesItemlessArrays(client *gitlabclient.Client) []violation {
	var vs []violation
	for _, listing := range listOtherSurfaces(client) {
		if !isCompactListing(listing) {
			vs = append(vs, auditItemlessArrays(listing.tools, listing.kind)...)
		}
	}
	return vs
}

// isCompactListing reports whether listing is one of the meta surface's
// compact mode.
func isCompactListing(listing surfaceListing) bool {
	return strings.HasPrefix(listing.kind, "meta "+config.MetaParamSchemaCompact)
}
