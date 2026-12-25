// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAuditItemlessArrays_FlagsEveryArrayWithoutItems verifies the rule
// reports a tool serving an array that does not describe its elements,
// wherever in the schema it sits, naming each path under the surface's label,
// and passes a tool whose every array does.
func TestAuditItemlessArrays_FlagsEveryArrayWithoutItems(t *testing.T) {
	listed := []*mcp.Tool{
		{Name: "gitlab_widget_clean", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}}},
		{Name: "gitlab_widget_update", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"patch": map[string]any{"type": "object", "properties": map[string]any{"names": map[string]any{"type": "array"}}},
			"ids":   map[string]any{"type": []any{"null", "array"}},
		}}},
	}

	got := auditItemlessArrays(listed, "individual")
	want := []violation{
		{"gitlab_widget_update", servedArrayCategory, "individual tool inputSchema carries an array with no items at properties/ids, properties/patch/properties/names, which OpenAI and Gemini refuse for the whole request"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auditItemlessArrays() = %+v\nwant %+v", got, want)
	}
}

// TestAuditOtherSurfacesItemlessArrays_ReadsEveryListingUnderItsLabel
// verifies every further listing is read, in its order, and its violations
// carry its own label, but for the compact ones, whose definitions drop what
// any array holds.
func TestAuditOtherSurfacesItemlessArrays_ReadsEveryListingUnderItsLabel(t *testing.T) {
	names := map[string]any{"type": "object", "$defs": map[string]any{"update": map[string]any{"properties": map[string]any{
		"names": map[string]any{"type": "array"},
	}}}}
	withOtherSurfaces(t, []surfaceListing{
		{kind: "meta full", tools: []*mcp.Tool{{Name: "gitlab_admin", InputSchema: names}}},
		{kind: "dynamic", tools: []*mcp.Tool{cleanTool("gitlab_find_action")}},
		{kind: "meta compact", tools: []*mcp.Tool{{Name: "gitlab_admin", InputSchema: names}}},
		{kind: "meta compact gitlab.com", tools: []*mcp.Tool{{Name: "gitlab_group", InputSchema: names}}},
		{kind: "meta full gitlab.com", tools: []*mcp.Tool{{Name: "gitlab_group", InputSchema: names}}},
	})

	got := auditOtherSurfacesItemlessArrays(nil)
	want := []violation{
		{"gitlab_admin", servedArrayCategory, "meta full tool inputSchema carries an array with no items at $defs/update/properties/names, which OpenAI and Gemini refuse for the whole request"},
		{"gitlab_group", servedArrayCategory, "meta full gitlab.com tool inputSchema carries an array with no items at $defs/update/properties/names, which OpenAI and Gemini refuse for the whole request"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auditOtherSurfacesItemlessArrays() = %+v\nwant %+v", got, want)
	}
}

// TestListOtherSurfaces_ServedSurfaces_DescribeTheElementsOfEveryArray lists
// what the rule reads beyond the metadata view's two listings, as the server
// serves it, and finds no array without items in any of them.
func TestListOtherSurfaces_ServedSurfaces_DescribeTheElementsOfEveryArray(t *testing.T) {
	for _, listing := range listOtherSurfaces(stubClient(t)) {
		if isCompactListing(listing) {
			continue
		}
		t.Run(listing.kind, func(t *testing.T) {
			if len(listing.tools) == 0 {
				t.Fatalf("the %s listing carries no tool, so the rule read nothing there", listing.kind)
			}
			if vs := auditItemlessArrays(listing.tools, listing.kind); len(vs) > 0 {
				t.Errorf("the %s listing serves arrays without items: %+v", listing.kind, vs)
			}
		})
	}
}
