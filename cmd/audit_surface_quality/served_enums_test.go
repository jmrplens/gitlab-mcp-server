// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAuditUnservableEnums_FlagsEveryEnumGeminiRefuses verifies the rule
// reports a tool serving an enum of integers or one holding an empty string,
// wherever in the schema it sits, naming each path under the surface's label,
// and passes a tool whose every enum is a list of non-empty strings.
func TestAuditUnservableEnums_FlagsEveryEnumGeminiRefuses(t *testing.T) {
	listed := []*mcp.Tool{
		{Name: "gitlab_widget_level", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"level": map[string]any{"type": "integer", "enum": []any{10, 20}},
		}}},
		{Name: "gitlab_widget_clean", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"sort": map[string]any{"type": "string", "enum": []any{"asc", "desc"}},
		}}},
		{Name: "gitlab_widget_nested", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"status": map[string]any{"enum": []any{"onTrack", ""}},
			"rules":  map[string]any{"type": "array", "items": map[string]any{"properties": map[string]any{"kind": map[string]any{"enum": []any{0, 1}}}}},
		}}},
	}

	got := auditUnservableEnums(listed, "individual")
	want := []violation{
		{"gitlab_widget_level", servedEnumCategory, "individual tool inputSchema carries an enum that is not a list of non-empty strings at properties/level, which Gemini refuses for the whole request"},
		{"gitlab_widget_nested", servedEnumCategory, "individual tool inputSchema carries an enum that is not a list of non-empty strings at properties/rules/items/properties/kind, properties/status, which Gemini refuses for the whole request"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auditUnservableEnums() = %+v\nwant %+v", got, want)
	}
}

// TestAuditOtherSurfacesUnservableEnums_ReadsEveryListingUnderItsLabel
// verifies every further listing is read, in its order, and its violations
// carry its own label.
func TestAuditOtherSurfacesUnservableEnums_ReadsEveryListingUnderItsLabel(t *testing.T) {
	levels := map[string]any{"type": "object", "$defs": map[string]any{"protect": map[string]any{"properties": map[string]any{
		"level": map[string]any{"enum": []any{0, 30}},
	}}}}
	withOtherSurfaces(t, []surfaceListing{
		{kind: "meta full", tools: []*mcp.Tool{{Name: "gitlab_branch", InputSchema: levels}}},
		{kind: "dynamic", tools: []*mcp.Tool{cleanTool("gitlab_find_action")}},
		{kind: "meta compact gitlab.com", tools: []*mcp.Tool{{Name: "gitlab_group", InputSchema: levels}}},
	})

	got := auditOtherSurfacesUnservableEnums(nil)
	want := []violation{
		{"gitlab_branch", servedEnumCategory, "meta full tool inputSchema carries an enum that is not a list of non-empty strings at $defs/protect/properties/level, which Gemini refuses for the whole request"},
		{"gitlab_group", servedEnumCategory, "meta compact gitlab.com tool inputSchema carries an enum that is not a list of non-empty strings at $defs/protect/properties/level, which Gemini refuses for the whole request"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auditOtherSurfacesUnservableEnums() = %+v\nwant %+v", got, want)
	}
}

// TestListOtherSurfaces_ServedSurfaces_CarryOnlyStringEnums lists what the
// rule reads beyond the metadata view's two listings, as the server serves
// it, and finds no enum Gemini refuses in any of them, the meta compact and
// full definitions included, which carried 38 and 56 of them before issue
// 1508.
func TestListOtherSurfaces_ServedSurfaces_CarryOnlyStringEnums(t *testing.T) {
	for _, listing := range listOtherSurfaces(stubClient(t)) {
		t.Run(listing.kind, func(t *testing.T) {
			if len(listing.tools) == 0 {
				t.Fatalf("the %s listing carries no tool, so the rule read nothing there", listing.kind)
			}
			if vs := auditUnservableEnums(listing.tools, listing.kind); len(vs) > 0 {
				t.Errorf("the %s listing serves enums Gemini refuses: %+v", listing.kind, vs)
			}
		})
	}
}
