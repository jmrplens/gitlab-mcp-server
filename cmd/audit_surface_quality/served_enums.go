// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The rule that every enum a served tool input schema carries is a list of
// non-empty strings.

package main

import (
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// servedEnumCategory is the category of a tool whose served input schema
// carries an enum that is not a list of non-empty strings.
const servedEnumCategory = "input-schema-enum"

// auditUnservableEnums flags every tool whose served input schema carries,
// anywhere, an enum that is not a list of non-empty strings
// ([toolutil.UnservableEnums]). Gemini's function declarations take a
// tool's schema mapped onto their OpenAPI-style parameters, whose enum holds
// strings only, and refuse the whole request for an enum of integers or an
// empty string in one, so every request of a client making that mapping
// fails while one tool it lists carries such an enum (issue 1508).
func auditUnservableEnums(tls []*mcp.Tool, kind string) []violation {
	var vs []violation
	for _, t := range tls {
		if found := toolutil.UnservableEnums(t.InputSchema); len(found) > 0 {
			vs = append(vs, violation{
				t.Name, servedEnumCategory,
				fmt.Sprintf("%s tool inputSchema carries an enum that is not a list of non-empty strings at %s, which Gemini refuses for the whole request", kind, strings.Join(found, ", ")),
			})
		}
	}
	return vs
}

// auditOtherSurfacesUnservableEnums applies [auditUnservableEnums] to every
// listing [listOtherSurfaces] returns, in its order: the meta compact and
// full modes, which serve each action's params inline, are where most such
// enums were served besides the individual surface.
func auditOtherSurfacesUnservableEnums(client *gitlabclient.Client) []violation {
	var vs []violation
	for _, listing := range listOtherSurfaces(client) {
		vs = append(vs, auditUnservableEnums(listing.tools, listing.kind)...)
	}
	return vs
}
