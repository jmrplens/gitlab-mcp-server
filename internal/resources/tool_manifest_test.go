// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// tool_manifest_test.go contains unit tests for the surface-aware
// tool manifest resources registered by [RegisterToolSurfaceResources].
// Tests build a small action catalog, register the manifest against an
// in-memory MCP server, and read entries via the URI template.
package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/surfaces"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// toolManifestSession registers the tool manifest resources against an
// in-memory MCP server and returns a connected client session. The
// session and server are torn down via [testing.T.Cleanup] callbacks.
func toolManifestSession(t *testing.T, opts ToolSurfaceResourceOptions) *mcp.ClientSession {
	t.Helper()

	server := mcp.NewServer(&mcp.Implementation{Name: "tool-manifest-test", Version: "0.0.1"}, nil)
	RegisterToolSurfaceResources(server, opts)

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// TestToolManifest_DynamicSurfaceUsesCanonicalActionIDs verifies that
// in dynamic mode the manifest uses the canonical "domain.action" IDs
// from the action catalog, sorted alphabetically, and that the
// per-entry detail resource exposes the dynamic call shape
// (params + top-level confirm for destructive actions). The
// x_confirmation extension is added on top of the params schema so
// LLMs know where to set the confirmation.
func TestToolManifest_DynamicSurfaceUsesCanonicalActionIDs(t *testing.T) {
	catalog := widgetCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic,
		Tools: []*mcp.Tool{
			{Name: "gitlab_execute_action", Title: "Execute"},
			{Name: "gitlab_find_action", Title: "Find"},
		},
		Catalog: catalog,
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	// Three entries: the two catalog actions, plus gitlab_find_action, which
	// is directly callable and belongs to no dispatcher.
	if manifest.Surface != toolSurfaceDynamic || manifest.VisibleToolCount != 2 || manifest.EntryCount != 3 {
		t.Fatalf("manifest = %+v, want dynamic with two visible tools and three entries", manifest)
	}
	if manifest.Entries[0].ID != "gitlab_find_action" {
		t.Fatalf("entries = %+v, want the directly callable find tool sorted first", manifest.Entries)
	}
	if manifest.Entries[1].ID != "widget.create" || manifest.Entries[2].ID != "widget.delete" {
		t.Fatalf("entries = %+v, want canonical dynamic IDs sorted", manifest.Entries)
	}

	detail := readToolDetail(t, session, "gitlab://tools/widget.delete")
	if detail.Kind != toolManifestKindDynamicAction || detail.Tool != "gitlab_execute_action" || detail.Action != "widget.delete" {
		t.Fatalf("detail = %+v, want dynamic execute shape", detail)
	}
	if detail.BackingTool != "gitlab_widget" || detail.BackingAction != "delete" {
		t.Fatalf("backing action = %+v, want gitlab_widget/delete", detail)
	}
	if detail.Call.ConfirmLocation != "confirm" || detail.Call.ParamsLocation != "params" {
		t.Fatalf("call = %+v, want dynamic top-level confirm", detail.Call)
	}
	schema := detail.InputSchema.(map[string]any)
	properties := schema["properties"].(map[string]any)
	if _, hasConfirm := properties["confirm"]; hasConfirm {
		t.Fatalf("dynamic detail schema includes params.confirm: %+v", properties)
	}
	confirmation := schema["x_confirmation"].(map[string]any)
	if confirmation["location"] != "gitlab_execute_action.confirm" {
		t.Fatalf("x_confirmation = %+v, want gitlab_execute_action.confirm", confirmation)
	}
}

// TestToolManifest_DynamicSurfaceSkipsActionsWithoutExecuteTool
// verifies that in dynamic mode the manifest lists no catalog actions when the
// gitlab_execute_action tool is not in the visible tools list, even if the
// action catalog is populated: without the dispatcher there is no way to run
// them. The visible "find" tool is still reported, and — being directly
// callable — keeps an entry of its own.
func TestToolManifest_DynamicSurfaceSkipsActionsWithoutExecuteTool(t *testing.T) {
	catalog := widgetCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic,
		Tools:   []*mcp.Tool{{Name: "gitlab_find_action", Title: "Find"}},
		Catalog: catalog,
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.VisibleToolCount != 1 {
		t.Fatalf("manifest = %+v, want the visible find tool reported", manifest)
	}
	for _, entry := range manifest.Entries {
		if entry.Kind == toolManifestKindDynamicAction {
			t.Fatalf("entries = %+v, want no dynamic action entries without the execute tool", manifest.Entries)
		}
	}
	if manifest.EntryCount != 1 || manifest.Entries[0].ID != "gitlab_find_action" {
		t.Fatalf("entries = %+v, want only the directly callable find tool", manifest.Entries)
	}
}

// TestToolManifest_UnknownSurfaceUsesIndividualDefaults verifies that
// an unrecognized surface value falls back to individual mode and that
// nil or empty tools are silently skipped. The remaining valid tool is
// rendered as a direct individual entry with the destructive
// confirmation flag wired to arguments.confirm.
func TestToolManifest_UnknownSurfaceUsesIndividualDefaults(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: "unknown",
		Tools: []*mcp.Tool{
			nil,
			{Name: ""},
			{Name: "gitlab_delete_project", Title: "Delete Project", InputSchema: "invalid", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true)}},
		},
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.Surface != toolSurfaceIndividual || manifest.VisibleToolCount != 1 || manifest.EntryCount != 1 {
		t.Fatalf("manifest = %+v, want individual surface with one valid tool", manifest)
	}
	detail := readToolDetail(t, session, "gitlab://tools/gitlab_delete_project")
	if len(detail.RequiredParams) != 0 || detail.Call.ConfirmLocation != "arguments.confirm" {
		t.Fatalf("detail = %+v, want no required params and destructive argument confirmation", detail)
	}
}

// TestToolManifest_MetaSurfaceUsesToolActionIDs verifies that in
// meta mode each entry uses the "gitlab_<tool>.<action>" ID format
// and that the params.confirm field is present in the per-action
// schema. The visible meta tool itself is also exposed as a
// "visible_tool" entry with arguments-based params.
func TestToolManifest_MetaSurfaceUsesToolActionIDs(t *testing.T) {
	catalog := widgetCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceMeta,
		Tools: []*mcp.Tool{{
			Name:        "gitlab_widget",
			Title:       "Widget",
			InputSchema: map[string]any{"type": "object"},
		}},
		Catalog:    catalog,
		MetaRoutes: catalog.ActionMaps(),
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.Surface != toolSurfaceMeta || manifest.VisibleToolCount != 1 || manifest.EntryCount != 2 {
		t.Fatalf("manifest = %+v, want meta surface with action entries", manifest)
	}
	if manifest.Entries[1].ID != "gitlab_widget.delete" {
		t.Fatalf("entries = %+v, want meta tool.action IDs", manifest.Entries)
	}

	detail := readToolDetail(t, session, "gitlab://tools/gitlab_widget.delete")
	if detail.Kind != toolManifestKindMetaAction || detail.Tool != "gitlab_widget" || detail.Action != "delete" {
		t.Fatalf("detail = %+v, want meta action", detail)
	}
	if detail.Call.ConfirmLocation != "params.confirm" {
		t.Fatalf("detail call/schema = %+v, want meta params confirmation", detail)
	}
	schema := detail.InputSchema.(map[string]any)
	properties := schema["properties"].(map[string]any)
	if _, hasConfirm := properties["confirm"]; !hasConfirm {
		t.Fatalf("meta detail schema missing params.confirm: %+v", properties)
	}

	visibleTool := readToolDetail(t, session, "gitlab://tools/gitlab_widget")
	if visibleTool.Kind != toolManifestKindVisibleTool || visibleTool.Call.ParamsLocation != "arguments" {
		t.Fatalf("visible tool detail = %+v, want direct meta-tool shape", visibleTool)
	}
}

// TestToolManifest_MetaSurfaceIncludesRouteOnlyActions verifies that
// actions present in the route map but not in the action catalog
// (route-only actions) are still surfaced in the meta-surface
// manifest with the right ID and required-params projection.
func TestToolManifest_MetaSurfaceIncludesRouteOnlyActions(t *testing.T) {
	catalog := widgetCatalog(t)
	routes := catalog.ActionMaps()
	routes["gitlab_widget"]["archive"] = toolutil.ActionRoute{InputSchema: map[string]any{
		"type":       "object",
		"required":   []string{"project_id"},
		"properties": map[string]any{"project_id": map[string]any{"type": "integer"}},
	}}
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface:    toolSurfaceMeta,
		Tools:      []*mcp.Tool{{Name: "gitlab_widget", Title: "Widget"}},
		Catalog:    catalog,
		MetaRoutes: routes,
	})

	detail := readToolDetail(t, session, "gitlab://tools/gitlab_widget.archive")
	if detail.Kind != toolManifestKindMetaAction || detail.Tool != "gitlab_widget" || detail.Action != "archive" {
		t.Fatalf("detail = %+v, want route-only meta action", detail)
	}
	if len(detail.RequiredParams) != 1 || detail.RequiredParams[0].Name != "project_id" {
		t.Fatalf("required params = %v, want project_id", detail.RequiredParams)
	}
	if detail.RequiredParams[0].Type != "integer" {
		t.Fatalf("required param type = %q, want integer; the manifest must not be type-blind", detail.RequiredParams[0].Type)
	}
}

// TestToolManifest_MetaSurfaceSkipsCatalogActionsMissingFromRoutes
// verifies that catalog actions whose route is not present in the
// visible route map are filtered out in meta mode. The remaining
// route-visible action is exposed in the manifest.
func TestToolManifest_MetaSurfaceSkipsCatalogActionsMissingFromRoutes(t *testing.T) {
	catalog := widgetCatalog(t)
	routes := map[string]toolutil.ActionMap{
		"gitlab_widget": {
			"create": catalog.ActionMaps()["gitlab_widget"]["create"],
		},
	}
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface:    toolSurfaceMeta,
		Tools:      []*mcp.Tool{{Name: "gitlab_widget", Title: "Widget"}},
		Catalog:    catalog,
		MetaRoutes: routes,
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.EntryCount != 1 || manifest.Entries[0].ID != "gitlab_widget.create" {
		t.Fatalf("entries = %+v, want only route-visible create action", manifest.Entries)
	}
}

// TestToolManifest_MetaSurfaceWithNoCatalog_StillPublishesItsRoutes verifies
// that a meta manifest built without a catalog publishes an entry per route
// instead of refusing or panicking.
//
// The catalog is what supplies an entry's domain, title and description, and
// this is the surface that has to work when it is absent: the manifest still
// has to tell a client what it can call. Every other meta test passes a
// catalog, so the branch that survives without one had never been taken —
// which also means a nil dereference on that path would have shipped.
func TestToolManifest_MetaSurfaceWithNoCatalog_StillPublishesItsRoutes(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceMeta,
		Tools:   []*mcp.Tool{{Name: "gitlab_widget", Title: "Widget"}},
		MetaRoutes: map[string]toolutil.ActionMap{
			"gitlab_widget": {"archive": toolutil.ActionRoute{InputSchema: map[string]any{"type": "object"}}},
		},
	})

	detail := readToolDetail(t, session, "gitlab://tools/gitlab_widget.archive")
	if detail.Kind != toolManifestKindMetaAction || detail.Tool != "gitlab_widget" || detail.Action != "archive" {
		t.Errorf("detail = %+v, want the route published as a meta action", detail)
	}
	if detail.Call.ActionLocation != "action" || detail.Call.ParamsLocation != "params" {
		t.Errorf("call shape = %+v, want the meta dispatcher's shape", detail.Call)
	}
}

// TestToolManifest_MetaSurfaceEntriesCarryTheCatalogsMetadata verifies that a
// meta entry the catalog knows about is published with the catalog's domain,
// title and description, not just with the ID its route provides.
//
// Why this needs its own test: the route map alone already produces an entry
// for every action, under the same ID, so a manifest built with the catalog
// ignored entirely has the same entry count and the same IDs as a correct
// one. What it loses is everything a model reads to choose between entries —
// which is the whole reason the manifest consults the catalog at all — and no
// assertion on counts or IDs can see that loss.
func TestToolManifest_MetaSurfaceEntriesCarryTheCatalogsMetadata(t *testing.T) {
	catalog := widgetCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface:    toolSurfaceMeta,
		Tools:      []*mcp.Tool{{Name: "gitlab_widget", Title: "Widget"}},
		Catalog:    catalog,
		MetaRoutes: catalog.ActionMaps(),
	})

	detail := readToolDetail(t, session, "gitlab://tools/gitlab_widget.delete")
	if detail.Domain != "widget" {
		t.Errorf("domain = %q, want widget from the catalog group", detail.Domain)
	}
	if detail.Title != "Delete Widget" {
		t.Errorf("title = %q, want the catalog's declared title", detail.Title)
	}
	if detail.Description != "Delete a widget." {
		t.Errorf("description = %q, want the catalog's description", detail.Description)
	}
}

// TestToolManifest_VisibleTools_AreSortedAndReadTheirAnnotations verifies the
// two things the visible-tools projection is responsible for: a deterministic
// order, and hints read from each tool's annotations rather than assumed.
//
// The order matters because the manifest is served to clients that diff it and
// to a freshness gate that compares bytes; a projection that preserved
// registration order would churn on nothing. The annotations matter because
// the two hints are read through different shapes — a bool and a pointer —
// and a tool that sets one and leaves the other unset is the case that tells
// "GitLab says this is not destructive" from "nobody said".
func TestToolManifest_VisibleTools_AreSortedAndReadTheirAnnotations(t *testing.T) {
	destructive := true
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Tools: []*mcp.Tool{
			{Name: "gitlab_zeta", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			{Name: "gitlab_alpha", Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive}},
			{Name: "gitlab_mid"},
		},
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	names := make([]string, 0, len(manifest.VisibleTools))
	for _, tool := range manifest.VisibleTools {
		names = append(names, tool.Name)
	}
	if got := strings.Join(names, ","); got != "gitlab_alpha,gitlab_mid,gitlab_zeta" {
		t.Errorf("visible tools = %q, want them sorted by name whatever order they were registered in", got)
	}

	byName := make(map[string]ToolSurfaceVisibleTool, len(manifest.VisibleTools))
	for _, tool := range manifest.VisibleTools {
		byName[tool.Name] = tool
	}
	if tool := byName["gitlab_zeta"]; !tool.ReadOnly || tool.Destructive {
		t.Errorf("gitlab_zeta = %+v, want read_only with no destructive hint set", tool)
	}
	if tool := byName["gitlab_alpha"]; tool.ReadOnly || !tool.Destructive {
		t.Errorf("gitlab_alpha = %+v, want destructive and not read-only", tool)
	}
	if tool := byName["gitlab_mid"]; tool.ReadOnly || tool.Destructive {
		t.Errorf("gitlab_mid = %+v, want neither hint for a tool carrying no annotations", tool)
	}
}

// TestToolManifestHelpers_DefensiveBranches verifies the defensive
// branches of [actionTitle] (no individual tool title, no tool/action
// names) and [metaRouteVisible] (nil route map).
func TestToolManifestHelpers_DefensiveBranches(t *testing.T) {
	if title := actionTitle(actioncatalog.Action{}); title != "" {
		t.Fatalf("actionTitle(empty) = %q, want empty", title)
	}
	if metaRouteVisible(nil, "gitlab_widget", "create") {
		t.Fatal("metaRouteVisible(nil) = true, want false")
	}

	// newSeeAlsoIndex(nil) must not panic on a nil catalog and must report
	// "no names known" via a nil map, which is what makes the resolvers
	// built on top of it drop every "See also:" reference instead of
	// indexing a non-existent catalog. How a clause is rewritten is
	// actioncatalog's, and its tests hold it.
	if index := newSeeAlsoIndex(nil); index != nil {
		t.Fatalf("newSeeAlsoIndex(nil) = %v, want nil", index)
	}
}

// TestActionTitle_NeedsBothNamesOrADeclaredOne states the three answers
// [actionTitle] can give, because the manifest's Title is what a model reads
// to tell two entries apart and a half-derived one ("_create", "Gitlab
// Widget ") is worse than none at all.
//
// The declared title winning is the half that had no test: every entry in the
// fixtures either declared one or derived one, and nothing compared the two,
// so the precedence could have been inverted and the manifest would still
// have carried a plausible-looking title for every entry.
func TestActionTitle_NeedsBothNamesOrADeclaredOne(t *testing.T) {
	declared := actioncatalog.Action{
		ToolName:       "gitlab_widget",
		Name:           "delete",
		IndividualTool: toolutil.IndividualToolSpec{Title: "Delete Widget"},
	}
	if title := actionTitle(declared); title != "Delete Widget" {
		t.Errorf("actionTitle(declared) = %q, want the declared title to win over the derived one", title)
	}

	derived := actionTitle(actioncatalog.Action{ToolName: "gitlab_widget", Name: "delete"})
	lowered := strings.ToLower(derived)
	if !strings.Contains(lowered, "widget") || !strings.Contains(lowered, "delete") {
		t.Errorf("actionTitle(undeclared) = %q, want a title derived from both the tool and the action name", derived)
	}

	// Either name alone is not enough: both halves of the pair are needed
	// before a title is derived at all.
	if title := actionTitle(actioncatalog.Action{Name: "create"}); title != "" {
		t.Errorf("actionTitle(no tool name) = %q, want empty", title)
	}
	if title := actionTitle(actioncatalog.Action{ToolName: "gitlab_widget"}); title != "" {
		t.Errorf("actionTitle(no action name) = %q, want empty", title)
	}
}

// TestSeeAlsoIndex_HoldsBothNamespacesAndNeverTheEmptyName verifies that the
// index holds every action under its canonical ID and, where it projects an
// individual tool, under that tool's name as well, and never under the empty
// name; and that a resolver built on it answers either spelling and says
// "unknown" for a name it does not hold.
//
// The empty name is the failure the first half is about: an action indexed
// under "" would be the answer to every reference this surface cannot
// resolve, and the clause it rewrote would point a model at an action it was
// never asked about. The canonical ID is the other namespace a clause is
// written in: a standalone surface tool's description reaches every surface
// verbatim, so its clause names IDs, and an index of tool names alone dropped
// every one of them from the dynamic manifest, the one whose catalog carries
// the standalone tools and so the one that projects their clauses.
func TestSeeAlsoIndex_HoldsBothNamespacesAndNeverTheEmptyName(t *testing.T) {
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget", BaseDomain: "widget"})
	group.SetAction(actioncatalog.Action{
		Name:           "create",
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_widget_create"},
	})
	group.SetAction(actioncatalog.Action{Name: "delete"})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}

	index := newSeeAlsoIndex(catalog)
	if _, indexed := index[""]; indexed {
		t.Error("newSeeAlsoIndex indexed an action under the empty name; every unresolvable reference would resolve to it")
	}
	keys := slices.Sorted(maps.Keys(index))
	if want := []string{"gitlab_widget_create", "widget.create", "widget.delete"}; !slices.Equal(keys, want) {
		t.Errorf("newSeeAlsoIndex() keys = %v, want %v: every canonical ID, and the individual tool name where one is projected", keys, want)
	}

	meta := metaSeeAlso(index, map[string]toolutil.ActionMap{"gitlab_widget": {"create": {}}})
	for _, name := range []string{"gitlab_widget_create", "widget.create"} {
		t.Run(name, func(t *testing.T) {
			if id, ok := meta(name); !ok || id != "gitlab_widget.create" {
				t.Errorf("metaSeeAlso(%q) = (%q, %v), want (gitlab_widget.create, true)", name, id, ok)
			}
		})
	}
	if id, ok := meta("gitlab_widget_delete"); ok {
		t.Errorf("metaSeeAlso(name the index does not hold) = (%q, true), want unresolved", id)
	}
	if id, ok := meta("widget.delete"); ok {
		t.Errorf("metaSeeAlso(ID of a route the surface hides) = (%q, true), want unresolved", id)
	}

	dynamic := dynamicSeeAlso(index)
	if id, ok := dynamic("widget.delete"); !ok || id != "widget.delete" {
		t.Errorf("dynamicSeeAlso(widget.delete) = (%q, %v), want (widget.delete, true)", id, ok)
	}
}

// TestParseToolManifestURI_AcceptsOneIDUnderThePrefix pins what the detail
// template accepts, one shape per row. The handler turns an unparsed URI into
// a resource-not-found, so every row here is the difference between serving
// an entry and refusing the read.
//
// The rejected shapes are the point: a URI that does not carry the prefix
// must not be read as an ID (it would be the whole URI), and a slash inside
// the ID must not be accepted (entry IDs carry none, and the SDK's template
// matching would already have handed this to another resource).
func TestParseToolManifestURI_AcceptsOneIDUnderThePrefix(t *testing.T) {
	cases := []struct {
		name string
		uri  string
		want string
	}{
		{name: "a canonical action ID", uri: "gitlab://tools/project.get", want: "project.get"},
		{name: "an individual tool name", uri: "gitlab://tools/gitlab_project_get", want: "gitlab_project_get"},
		{name: "case and padding are normalized", uri: "gitlab://tools/  Project.Get  ", want: "project.get"},
		{name: "another resource's URI is not an ID", uri: "gitlab://project/42/issues", want: ""},
		// Without the prefix there is no ID, whatever the rest looks like.
		// A bare word is the one shape that says so on its own: every other
		// rejected URI here also carries a slash, so it would still be
		// refused by the rule about slashes even if the prefix were not
		// required at all.
		{name: "a bare word carries no prefix and so names no entry", uri: "tools", want: ""},
		{name: "the prefix alone names no entry", uri: "gitlab://tools/", want: ""},
		{name: "an ID may not carry a slash", uri: "gitlab://tools/project/get", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseToolManifestURI(tc.uri); got != tc.want {
				t.Errorf("parseToolManifestURI(%q) = %q, want %q", tc.uri, got, tc.want)
			}
		})
	}
}

// TestNewToolSurfaceSnapshot_SubscriptionsSection_FollowsWhatIsOffered covers
// the manifest's subscriptions block, which is how a client discovers that
// resources/subscribe is answered here and for which URI templates.
//
// The section is absent rather than empty when nothing is subscribable, which
// is the minimal capability surface. Both directions are asserted because the
// failure that matters is the pair coming apart: a client reading
// "supported" and subscribing would be refused, and one reading nothing would
// poll instead of subscribing to a server that would have told it.
func TestNewToolSurfaceSnapshot_SubscriptionsSection_FollowsWhatIsOffered(t *testing.T) {
	templates := []string{
		"gitlab://project/{project_id}/issue/{issue_iid}",
		"gitlab://project/{project_id}/pipeline/{pipeline_id}",
	}
	offered := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface:                  toolSurfaceIndividual,
		SubscribableURITemplates: templates,
	})
	subscriptions := offered.manifest.Subscriptions
	if subscriptions == nil {
		t.Fatal("no subscriptions section on a server that lists subscribable templates")
	}
	if !subscriptions.Supported {
		t.Error("the section reports subscriptions unsupported while listing subscribable templates")
	}
	if !reflect.DeepEqual(subscriptions.SubscribableURITemplates, templates) {
		t.Errorf("SubscribableURITemplates = %v, want %v", subscriptions.SubscribableURITemplates, templates)
	}
	if !strings.Contains(subscriptions.Notification, "notifications/resources/updated") {
		t.Errorf("Notification = %q, want the notification a subscriber waits for", subscriptions.Notification)
	}

	withheld := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{Surface: toolSurfaceIndividual})
	if withheld.manifest.Subscriptions != nil {
		t.Errorf("subscriptions advertised (%+v) by a server that offers none", withheld.manifest.Subscriptions)
	}
}

// TestToolManifest_IndividualSurfaceUsesDirectToolIDs verifies that
// in individual mode the manifest uses the bare MCP tool name as the
// entry ID, that the per-entry detail exposes arguments-based params
// and a destructive argument.confirm location, and that the tool's
// ReadOnly annotation is reflected in the detail payload.
func TestToolManifest_IndividualSurfaceUsesDirectToolIDs(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceIndividual,
		Tools: []*mcp.Tool{{
			Name:        "gitlab_get_project",
			Title:       "Get Project",
			Description: "Get one project.",
			InputSchema: map[string]any{
				"type":       "object",
				"required":   []any{"project_id"},
				"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
			},
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false)},
		}},
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.Surface != toolSurfaceIndividual || manifest.EntryCount != 1 || manifest.Entries[0].ID != "gitlab_get_project" {
		t.Fatalf("manifest = %+v, want direct individual tool entry", manifest)
	}
	detail := readToolDetail(t, session, "gitlab://tools/gitlab_get_project")
	if detail.Kind != toolManifestKindIndividualTool || detail.Tool != "gitlab_get_project" || !detail.ReadOnly {
		t.Fatalf("detail = %+v, want read-only individual tool", detail)
	}
	if detail.Call.ParamsLocation != "arguments" || len(detail.RequiredParams) != 1 || detail.RequiredParams[0].Name != "project_id" {
		t.Fatalf("detail call/required params = %+v, want direct arguments project_id", detail)
	}
}

// TestToolManifest_Detail_CarriesTheFineGrainedRequirement verifies an
// action's detail serves what a fine-grained token needs for it, worded from
// the generated table, on every surface and under every key the detail is
// read by: the surface's own entry and the canonical ID aliased to it. An
// action the table holds no row for, such as the widget fixture's, is served
// without the block rather than with an empty one.
func TestToolManifest_Detail_CarriesTheFineGrainedRequirement(t *testing.T) {
	const id = "project.get"
	domain := domainSurfaceCatalog(t)
	action, ok := domain.Action(id)
	if !ok {
		t.Fatalf("the catalog has no %s", id)
	}
	want := actiongrants.Table().Describe(actiongrants.Requirement(id))
	if want == nil {
		t.Fatalf("the generated table has no row for %s; regenerate it with make gen-action-grants", id)
	}
	cases := []struct {
		name string
		opts ToolSurfaceResourceOptions
		keys []string
	}{
		{
			name: toolSurfaceDynamic,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceDynamic, Catalog: domain,
				Tools: []*mcp.Tool{{Name: "gitlab_execute_action"}, {Name: "gitlab_find_action"}},
			},
			keys: []string{id},
		},
		{
			name: toolSurfaceMeta,
			opts: ToolSurfaceResourceOptions{Surface: toolSurfaceMeta, Catalog: domain, MetaRoutes: domain.ActionMaps()},
			keys: []string{metaManifestID(action.ToolName, action.Name), id},
		},
		{
			name: toolSurfaceIndividual,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceIndividual, Catalog: domain,
				Tools: []*mcp.Tool{{Name: action.IndividualTool.Name}},
			},
			keys: []string{action.IndividualTool.Name, id},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			snapshot := newToolSurfaceSnapshot(testCase.opts)
			for _, key := range testCase.keys {
				if got := snapshot.details[key].FineGrained; !reflect.DeepEqual(got, want) {
					t.Errorf("details[%s].FineGrained = %+v, want %+v", key, got, want)
				}
			}
		})
	}
	t.Run("no row", func(t *testing.T) {
		widgets := widgetCatalog(t)
		snapshot := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
			Surface: toolSurfaceDynamic, Catalog: widgets,
			Tools: []*mcp.Tool{{Name: "gitlab_execute_action"}},
		})
		for key, detail := range snapshot.details {
			if detail.FineGrained != nil {
				t.Errorf("details[%s] carries a fine-grained block for an action the table has no row for", key)
			}
		}
	})
}

// TestToolManifest_StandaloneDetail_CarriesTheFineGrainedRequirement verifies
// a standalone tool the meta and individual surfaces register beside their
// catalog finds its row through the map of standalone actions: it carries the
// block of the action it is, none when the map is absent or names an action
// the table has no row for, and the map gives no detail to a tool the server
// did not register.
func TestToolManifest_StandaloneDetail_CarriesTheFineGrainedRequirement(t *testing.T) {
	const name, standaloneID = "gitlab_discover_project", "discover_project.resolve"
	domain := domainSurfaceCatalog(t)
	want := actiongrants.Table().Describe(actiongrants.Requirement(standaloneID))
	if want == nil {
		t.Fatalf("the generated table has no row for %s; regenerate it with make gen-action-grants", standaloneID)
	}
	for _, surface := range []string{toolSurfaceMeta, toolSurfaceIndividual} {
		t.Run(surface, func(t *testing.T) {
			opts := ToolSurfaceResourceOptions{
				Surface: surface, Catalog: domain, MetaRoutes: domain.ActionMaps(),
				Tools: []*mcp.Tool{{Name: name}, {Name: "gitlab_no_row"}},
			}
			if got := newToolSurfaceSnapshot(opts).details[name].FineGrained; got != nil {
				t.Errorf("with no standalone map, details[%s] carries %+v", name, got)
			}
			opts.StandaloneActions = map[string]string{name: standaloneID, "gitlab_no_row": "nowhere.none", "gitlab_not_registered": standaloneID}
			snapshot := newToolSurfaceSnapshot(opts)
			if got := snapshot.details[name].FineGrained; !reflect.DeepEqual(got, want) {
				t.Errorf("details[%s].FineGrained = %+v, want %+v", name, got, want)
			}
			if got := snapshot.details["gitlab_no_row"].FineGrained; got != nil {
				t.Errorf("a tool whose action the table has no row for carries %+v", got)
			}
			if _, filed := snapshot.details["gitlab_not_registered"]; filed {
				t.Error("a standalone tool this server does not register was given a detail")
			}
		})
	}
}

// projectGetWithheld binds a client whose authority withholds project.get,
// which is what a fine-grained session's requests carry.
func projectGetWithheld() context.Context {
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{
		Version: "19.4.1-ee",
		Actions: []finegrained.Requirement{{ID: "project.get", Denied: &finegrained.Denial{
			Cause: finegrained.CauseTypeUndeclared, Element: "Namespace", Effect: finegrained.EffectNull,
		}}},
	}, finegrained.FallbackNone, ""))
	return gitlabclient.WithClient(context.Background(), client)
}

// entryIDs returns a manifest's entry IDs.
func entryIDs(manifest ToolSurfaceManifest) []string {
	ids := make([]string, 0, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

// visibleNames returns a manifest's visible tool names.
func visibleNames(manifest ToolSurfaceManifest) []string {
	names := make([]string, 0, len(manifest.VisibleTools))
	for _, tool := range manifest.VisibleTools {
		names = append(names, tool.Name)
	}
	return names
}

// narrowedRead is what one surface's narrowed read of the manifest must hold:
// the entry of the withheld action gone, the entry of an action the session
// may run kept, a tool none of whose actions it may run gone ("" when the
// surface has none) and a tool it may run kept.
type narrowedRead struct {
	gone, kept, goneTool, keptTool string
}

// check holds a narrowed read to r against the shared manifest it came from.
func (r narrowedRead) check(t *testing.T, shared, narrowed ToolSurfaceManifest) {
	t.Helper()
	if slices.Contains(entryIDs(narrowed), r.gone) || !slices.Contains(entryIDs(shared), r.gone) {
		t.Errorf("entry %s: shared %v, narrowed %v; want it in the first only", r.gone, slices.Contains(entryIDs(shared), r.gone), slices.Contains(entryIDs(narrowed), r.gone))
	}
	if !slices.Contains(entryIDs(narrowed), r.kept) {
		t.Errorf("entry %s, whose action the session may run, was removed", r.kept)
	}
	if r.goneTool != "" && slices.Contains(visibleNames(narrowed), r.goneTool) {
		t.Errorf("visible tool %s stays listed for a session that may run none of its actions", r.goneTool)
	}
	if !slices.Contains(visibleNames(narrowed), r.keptTool) {
		t.Errorf("visible tool %s was removed", r.keptTool)
	}
	if narrowed.EntryCount != len(narrowed.Entries) || narrowed.VisibleToolCount != len(narrowed.VisibleTools) {
		t.Errorf("counts %d/%d, want %d/%d", narrowed.EntryCount, narrowed.VisibleToolCount, len(narrowed.Entries), len(narrowed.VisibleTools))
	}
}

// TestToolManifest_FineGrained_ReadNarrowedToWhatTheSessionMayRun verifies a
// fine-grained session's read of the manifest leaves out, on every surface, the
// entries of an action it may not run and a tool whose every action it may not
// run, with the counts following, while a tool that runs other actions too, or
// none of the catalog's, stays; and that a classic session and the server's
// own read are served the shared snapshot itself.
func TestToolManifest_FineGrained_ReadNarrowedToWhatTheSessionMayRun(t *testing.T) {
	domain := domainSurfaceCatalog(t)
	action, ok := domain.Action("project.get")
	if !ok {
		t.Fatal("the catalog has no project.get")
	}
	list, ok := domain.Action("project.list")
	if !ok {
		t.Fatal("the catalog has no project.list")
	}
	cases := []struct {
		name     string
		opts     ToolSurfaceResourceOptions
		read     narrowedRead
		keptTool string
	}{
		{
			name: toolSurfaceDynamic,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceDynamic, Catalog: domain,
				Tools: []*mcp.Tool{{Name: "gitlab_execute_action"}, {Name: "gitlab_find_action"}},
			},
			read: narrowedRead{gone: "project.get", kept: "project.list", keptTool: "gitlab_execute_action"},
		},
		{
			name: toolSurfaceMeta,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceMeta, Catalog: domain, MetaRoutes: domain.ActionMaps(),
				Tools:       []*mcp.Tool{{Name: action.ToolName}, {Name: "gitlab_lonely"}},
				ToolActions: map[string][]string{action.ToolName: {"project.get", "project.list"}, "gitlab_lonely": {"project.get"}},
			},
			read: narrowedRead{
				gone: metaManifestID(action.ToolName, action.Name), kept: metaManifestID(list.ToolName, list.Name),
				goneTool: "gitlab_lonely", keptTool: action.ToolName,
			},
		},
		{
			name: toolSurfaceIndividual,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceIndividual, Catalog: domain,
				Tools: []*mcp.Tool{{Name: action.IndividualTool.Name}, {Name: list.IndividualTool.Name}, {Name: "gitlab_find_action"}},
				ToolActions: map[string][]string{
					action.IndividualTool.Name: {"project.get"}, list.IndividualTool.Name: {"project.list"},
				},
			},
			read: narrowedRead{
				gone: action.IndividualTool.Name, kept: list.IndividualTool.Name,
				goneTool: action.IndividualTool.Name, keptTool: "gitlab_find_action",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := newToolSurfaceSnapshot(tc.opts)
			tc.read.check(t, snapshot.manifest, snapshot.manifestFor(projectGetWithheld()))
			for name, ctx := range map[string]context.Context{
				"classic":    context.Background(),
				"inspection": toolutil.WithInternalInspection(projectGetWithheld()),
			} {
				if got := snapshot.manifestFor(ctx); len(got.Entries) != len(snapshot.manifest.Entries) || &got.Entries[0] != &snapshot.manifest.Entries[0] {
					t.Errorf("a %s read was not served the shared snapshot", name)
				}
			}
		})
	}
}

// BenchmarkToolManifest_FineGrainedRead measures one read of gitlab://tools by
// a phase B session on the individual surface over the whole catalog: the copy
// of the shared snapshot narrowed to what its grant lists, which is the one
// cost the manifest adds for a fine-grained session (the snapshot itself is
// marshaled on every read for every session already).
func BenchmarkToolManifest_FineGrainedRead(b *testing.B) {
	catalog := domainSurfaceCatalog(b)
	opts := ToolSurfaceResourceOptions{Surface: toolSurfaceIndividual, Catalog: catalog, ToolActions: map[string][]string{}}
	for _, action := range catalog.Actions() {
		name := action.IndividualTool.Name
		if name == "" {
			continue
		}
		opts.Tools = append(opts.Tools, &mcp.Tool{Name: name})
		opts.ToolActions[name] = []string{string(action.ID)}
	}
	snapshot := newToolSurfaceSnapshot(opts)
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Judge(actiongrants.Table(), finegrained.Reading{
		Grant: finegrained.Grant{Scopes: []finegrained.Scope{{
			Access: finegrained.AccessSelectedMemberships, Namespace: finegrained.NamespaceGroup, NamespaceID: 1,
			Permissions: []string{"read_project", "read_merge_request"},
		}}},
		Version: actiongrants.Table().Version,
	}))
	ctx := gitlabclient.WithClient(context.Background(), client)
	b.ReportAllocs()
	for b.Loop() {
		snapshot.manifestFor(ctx)
	}
}

// TestToolManifest_FineGrained_WithheldDetailSaysWhy verifies the detail of an
// action a fine-grained session may not run is served, carrying why in the
// words a call to it is refused with, rather than answered not found; and that
// every other detail, a classic read and the server's own, carries nothing.
func TestToolManifest_FineGrained_WithheldDetailSaysWhy(t *testing.T) {
	domain := domainSurfaceCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic, Catalog: domain,
		Tools: []*mcp.Tool{{Name: "gitlab_execute_action"}, {Name: "gitlab_find_action"}},
	})
	if detail := readToolDetail(t, session, "gitlab://tools/project.get"); detail.Withheld != nil {
		t.Errorf("a classic read of the detail carries %+v", detail.Withheld)
	}
	snapshot := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{Surface: toolSurfaceDynamic, Catalog: domain, Tools: []*mcp.Tool{{Name: "gitlab_execute_action"}}})
	withheld := snapshot.detailFor(projectGetWithheld(), "project.get", snapshot.details["project.get"])
	if withheld.Withheld == nil || withheld.Withheld.Cause != string(finegrained.CauseTypeUndeclared) ||
		!strings.HasPrefix(withheld.Withheld.Message, `action "project.get" exists but is not available to a fine-grained personal access token`) {
		t.Errorf("withheld detail = %+v", withheld.Withheld)
	}
	if withheld.ID != "project.get" || withheld.FineGrained == nil {
		t.Errorf("withheld detail lost the entry it describes: %+v", withheld)
	}
	for name, read := range map[string]func() ToolSurfaceDetail{
		"another action": func() ToolSurfaceDetail {
			return snapshot.detailFor(projectGetWithheld(), "project.list", snapshot.details["project.list"])
		},
		"a key that runs no action": func() ToolSurfaceDetail {
			return snapshot.detailFor(projectGetWithheld(), "gitlab_execute_action", snapshot.details["gitlab_execute_action"])
		},
		"the server's own read": func() ToolSurfaceDetail {
			return snapshot.detailFor(toolutil.WithInternalInspection(projectGetWithheld()), "project.get", snapshot.details["project.get"])
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := read(); got.Withheld != nil {
				t.Errorf("detail carries %+v", got.Withheld)
			}
		})
	}
}

// projectReadsWithheld binds a client whose authority withholds project.get
// and project.list for two different reasons.
func projectReadsWithheld() context.Context {
	client := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{
		Version: "19.4.1-ee",
		Actions: []finegrained.Requirement{
			{ID: "project.get", Denied: &finegrained.Denial{Cause: finegrained.CauseTypeUndeclared, Element: "Namespace", Effect: finegrained.EffectNull}},
			{ID: "project.list", Denied: &finegrained.Denial{Cause: finegrained.CauseMutationUndeclared, Element: "projectList", Effect: finegrained.EffectNull}},
		},
	}, finegrained.FallbackNone, ""))
	return gitlabclient.WithClient(context.Background(), client)
}

// TestToolManifest_FineGrained_MetaToolWithEveryActionWithheldSaysWhy verifies
// the meta surface's detail of a tool a fine-grained session may run none of
// the actions of, which tools/list and the manifest's visible tools leave out,
// is served with why for each of its actions in the words a call is refused
// with; and that a tool the session may run one action of, a classic read and
// the server's own read carry nothing.
func TestToolManifest_FineGrained_MetaToolWithEveryActionWithheldSaysWhy(t *testing.T) {
	domain := domainSurfaceCatalog(t)
	action, ok := domain.Action("project.get")
	if !ok {
		t.Fatal("the catalog has no project.get")
	}
	snapshot := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface: toolSurfaceMeta, Catalog: domain, MetaRoutes: domain.ActionMaps(),
		Tools: []*mcp.Tool{{Name: action.ToolName}, {Name: "gitlab_partial"}},
		ToolActions: map[string][]string{
			action.ToolName:  {"project.get", "project.list"},
			"gitlab_partial": {"project.get", "project.unrecorded"},
		},
	})
	session := projectReadsWithheld()
	if slices.Contains(visibleNames(snapshot.manifestFor(session)), action.ToolName) {
		t.Fatalf("the narrowed manifest still lists %s, so this test is not about a withheld tool", action.ToolName)
	}

	detail := snapshot.detailFor(session, action.ToolName, snapshot.details[action.ToolName])
	if detail.Withheld == nil || len(detail.Withheld.Actions) != 2 || detail.Withheld.Cause != "" || detail.Withheld.Message != "" {
		t.Fatalf("the detail of %s carries %+v, want one reason per action and no reason of the tool's own", action.ToolName, detail.Withheld)
	}
	for i, want := range []struct{ id, cause string }{
		{"project.get", string(finegrained.CauseTypeUndeclared)},
		{"project.list", string(finegrained.CauseMutationUndeclared)},
	} {
		t.Run(want.id, func(t *testing.T) {
			got := detail.Withheld.Actions[i]
			prefix := fmt.Sprintf("action %q exists but is not available to a fine-grained personal access token", want.id)
			if got.ID != want.id || got.Cause != want.cause || !strings.HasPrefix(got.Message, prefix) {
				t.Errorf("action %d of the withheld block = %+v, want %s for %s in the words a call is refused with", i, got, want.cause, want.id)
			}
		})
	}
	if detail.ID != action.ToolName {
		t.Errorf("the withheld detail lost the tool it describes: %+v", detail.ToolSurfaceEntry)
	}

	for name, read := range map[string]func() ToolSurfaceDetail{
		"a tool the session may run one action of": func() ToolSurfaceDetail {
			return snapshot.detailFor(session, "gitlab_partial", snapshot.details["gitlab_partial"])
		},
		"a classic read": func() ToolSurfaceDetail {
			return snapshot.detailFor(context.Background(), action.ToolName, snapshot.details[action.ToolName])
		},
		"the server's own read": func() ToolSurfaceDetail {
			return snapshot.detailFor(toolutil.WithInternalInspection(session), action.ToolName, snapshot.details[action.ToolName])
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := read(); got.Withheld != nil {
				t.Errorf("detail carries %+v", got.Withheld)
			}
		})
	}
}

// TestToolManifestTemplate_NotFound verifies that the
// "gitlab://tools/{id}" template resource returns a
// ResourceNotFoundError for unknown IDs, empty IDs, slash-separated
// IDs, and unrelated URI schemes.
func TestToolManifestTemplate_NotFound(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{Surface: toolSurfaceIndividual})

	for _, uri := range []string{
		"gitlab://tools/unknown",
		"gitlab://tools/",
		"gitlab://tools/a/b",
		"unrelated://uri",
	} {
		t.Run(uri, func(t *testing.T) {
			_, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
			if err == nil {
				t.Error("expected ResourceNotFoundError")
			}
		})
	}
}

// TestToolSurfaceResourceURIs_Registration_NamesExactlyWhatItServes verifies
// the list the e2e coverage command counts at the tool-surface grain against
// the server itself: it is exactly what [RegisterToolSurfaceResources] makes a
// session list, and none of it is in [NewHandlerIndex], which is the catalog
// registered from the capability surface alone.
//
// Both halves are the claim the list stands for. A name missing from it would
// leave that resource counted once per capability surface while its content
// changes with the tool surface, and a name the capability catalog also
// registers would be a resource whose content the tool surface does not
// decide, counted at a grain it does not vary along.
func TestToolSurfaceResourceURIs_Registration_NamesExactlyWhatItServes(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{Surface: toolSurfaceIndividual})
	ctx := context.Background()
	listed, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources() error = %v", err)
	}
	templates, err := session.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates() error = %v", err)
	}
	var served []string
	for _, resource := range listed.Resources {
		served = append(served, resource.URI)
	}
	for _, template := range templates.ResourceTemplates {
		served = append(served, template.URITemplate)
	}
	slices.Sort(served)

	named := ToolSurfaceResourceURIs()
	slices.Sort(named)
	if !slices.Equal(named, served) {
		t.Errorf("ToolSurfaceResourceURIs() = %q, want what registration serves, %q", named, served)
	}
	index := NewHandlerIndex(registrarTestClient(t))
	for _, uri := range named {
		t.Run(uri, func(t *testing.T) {
			if _, captured := index[uri]; captured {
				t.Errorf("%s is in the capability catalog's handler index too, so no tool surface decides it", uri)
			}
		})
	}
}

// widgetCatalog builds a small in-memory action catalog with a
// "widget" domain that contains one destructive "delete" action and
// one "create" action. Used as test input for the tool manifest
// surface tests.
func widgetCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget", BaseDomain: "widget"})
	group.SetAction(actioncatalog.Action{Name: "delete", Route: toolutil.ActionRoute{
		InputSchema: map[string]any{
			"type":       "object",
			"required":   []any{"project_id"},
			"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
		},
		Destructive: true,
	}, IndividualTool: toolutil.IndividualToolSpec{Title: "Delete Widget", Description: "Delete a widget."}})
	group.SetAction(actioncatalog.Action{Name: "create", Route: toolutil.ActionRoute{InputSchema: map[string]any{"type": "object"}}})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	return catalog
}

// readToolManifest reads a tool manifest resource and decodes it as a
// [ToolSurfaceManifest]. It fails the test on read or unmarshal error.
func readToolManifest(t *testing.T, session *mcp.ClientSession, uri string) ToolSurfaceManifest {
	t.Helper()
	result, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	var manifest ToolSurfaceManifest
	if uErr := json.Unmarshal([]byte(result.Contents[0].Text), &manifest); uErr != nil {
		t.Fatalf("unmarshal manifest: %v", uErr)
	}
	return manifest
}

// readResourceText reads a resource and returns its body as served, for a
// comparison that must not be laundered by decoding: two bodies differing
// only in key order decode alike and are not the same bytes on the wire.
func readResourceText(t *testing.T, session *mcp.ClientSession, uri string) string {
	t.Helper()
	result, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(result.Contents) != 1 {
		t.Fatalf("read %s returned %d contents, want 1", uri, len(result.Contents))
	}
	return result.Contents[0].Text
}

// readToolDetail reads a per-entry tool manifest detail and decodes it
// as a [ToolSurfaceDetail]. It fails the test on read or unmarshal
// error.
func readToolDetail(t *testing.T, session *mcp.ClientSession, uri string) ToolSurfaceDetail {
	t.Helper()
	result, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	var detail ToolSurfaceDetail
	if uErr := json.Unmarshal([]byte(result.Contents[0].Text), &detail); uErr != nil {
		t.Fatalf("unmarshal detail: %v", uErr)
	}
	return detail
}

// TestManifestRequiredParams_SplitsUnconditionalFromAlternatives verifies
// the manifest's requirement semantics table-driven: the top-level
// "required" list is published as unconditional, anyOf/oneOf branch
// requirements become alternative groups, and names already required at
// the top level are not repeated inside a group.
func TestManifestRequiredParams_SplitsUnconditionalFromAlternatives(t *testing.T) {
	tests := []struct {
		name       string
		schema     map[string]any
		wantParams string
		wantGroups string
	}{
		{"nil schema yields nothing", nil, "", ""},
		{
			"top-level required is unconditional and typed",
			map[string]any{
				"required":   []any{"project_id"},
				"properties": map[string]any{"project_id": map[string]any{"type": "integer"}},
			},
			"project_id:integer", "",
		},
		{
			"anyOf branches become groups, not requirements",
			map[string]any{
				"anyOf": []any{
					"ignored",
					map[string]any{"required": []any{"file_name", "content"}},
					map[string]any{"required": []any{"files"}},
				},
				"properties": map[string]any{"files": map[string]any{"type": "array"}},
			},
			"", "file_name,content|files:array",
		},
		{
			"oneOf branches join the groups",
			map[string]any{"oneOf": []any{map[string]any{"required": []any{"branch"}}}},
			"", "branch",
		},
		{
			"top-level names are not repeated inside groups",
			map[string]any{
				"required": []any{"project_id"},
				"anyOf":    []any{map[string]any{"required": []any{"project_id", "name"}}},
			},
			"project_id", "name",
		},
		{
			// Every call satisfies a branch that adds nothing beyond the top
			// level, so the anyOf asks nothing more of it. Publishing the
			// other branch as a group, as this case once expected, told a
			// client that name was needed when no call has to send it.
			"a branch adding nothing beyond the top level leaves no group to satisfy",
			map[string]any{
				"required": []any{"project_id"},
				"anyOf": []any{
					map[string]any{"required": []any{"project_id"}},
					map[string]any{"required": []any{"name"}},
				},
			},
			"project_id", "",
		},
		{
			"a branch requiring nothing leaves no group to satisfy",
			map[string]any{"anyOf": []any{
				map[string]any{"required": []any{}},
				map[string]any{"required": []any{"files"}},
			}},
			"", "",
		},
		{
			// The SDK types a nullable Go slice as ["null","array"], so the
			// null half is schema plumbing rather than something a caller
			// passes; a genuinely multi-typed parameter keeps every type it
			// declares, joined.
			"a multi-type parameter drops null and joins what is left",
			map[string]any{
				"required": []any{"project_id", "tags"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": []any{"integer", "string"}},
					"tags":       map[string]any{"type": []any{"null", "array"}},
				},
			},
			"project_id:integer|string,tags:array", "",
		},
		{
			// A type list is JSON, so its entries can be anything; only
			// non-empty strings name a type, and an entry that is neither
			// must not reach the manifest as an empty type name.
			"a type list ignores entries that do not name a type",
			map[string]any{
				"required": []any{"value"},
				"properties": map[string]any{
					"value": map[string]any{"type": []any{"", 42, "boolean"}},
				},
			},
			"value:boolean", "",
		},
		{
			// The same rule on the requirement list itself: an entry that is
			// not a name must be dropped rather than published as a
			// parameter with no name, which a client cannot send.
			"a branch's requirement list ignores entries that do not name a parameter",
			map[string]any{"oneOf": []any{map[string]any{"required": []any{"branch", 42, ""}}}},
			"", "branch",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := renderParams(manifestRequiredParams(tt.schema)); got != tt.wantParams {
				t.Errorf("manifestRequiredParams() = %q, want %q", got, tt.wantParams)
			}
			groups := manifestAlternativeRequiredParams(tt.schema)
			rendered := make([]string, 0, len(groups))
			for _, group := range groups {
				rendered = append(rendered, renderParams(group))
			}
			if got := strings.Join(rendered, "|"); got != tt.wantGroups {
				t.Errorf("manifestAlternativeRequiredParams() = %q, want %q", got, tt.wantGroups)
			}
		})
	}
}

// TestToolManifest_ExclusiveGroups_ArePublishedOnEverySurface verifies that
// every manifest entry naming alternative groups says when a call completes
// exactly one of them, on each surface and for each way an entry is built: a
// dynamic action, a meta action from the catalog, a meta action its route
// alone publishes, an individual tool read from the catalog action it runs,
// and one that runs no catalog action, read from its own input schema.
// Groups from a oneOf, GitLab's exactly_one_of, are exclusive; groups from an
// anyOf are not and carry no flag. The groups alone were documented as a
// choice of which a call satisfies at least one, which told a client reading
// the manifest that an LDAP link could be added by a common name and a filter
// together, and GitLab refuses that call.
//
// An individual tool is served with no combinator at the root of its input
// schema, since the Anthropic Messages API refuses a tool list holding one, so
// its groups are read from the catalog's schema of the action, where the rule
// is kept as data.
func TestToolManifest_ExclusiveGroups_ArePublishedOnEverySurface(t *testing.T) {
	selector := func(keyword string) map[string]any {
		return map[string]any{
			"type":       "object",
			"properties": map[string]any{"cn": map[string]any{"type": "string"}, "filter": map[string]any{"type": "string"}},
			keyword:      []any{map[string]any{"required": []any{"cn"}}, map[string]any{"required": []any{"filter"}}},
		}
	}
	served := map[string]any{
		"type":       "object",
		"properties": map[string]any{"cn": map[string]any{"type": "string"}, "filter": map[string]any{"type": "string"}},
	}
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget", BaseDomain: "widget"})
	group.SetAction(actioncatalog.Action{Name: "link", Route: toolutil.ActionRoute{InputSchema: selector("oneOf")}})
	group.SetAction(actioncatalog.Action{Name: "tag", Route: toolutil.ActionRoute{InputSchema: selector("anyOf")}})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	routes := catalog.ActionMaps()
	routes["gitlab_widget"]["unlink"] = toolutil.ActionRoute{InputSchema: selector("oneOf")}

	surfaces := []struct {
		name string
		opts ToolSurfaceResourceOptions
		want map[string]bool
	}{
		{
			name: "dynamic",
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceDynamic,
				Tools:   []*mcp.Tool{{Name: "gitlab_execute_action"}},
				Catalog: catalog,
			},
			want: map[string]bool{"widget.link": true, "widget.tag": false},
		},
		{
			name: "meta",
			opts: ToolSurfaceResourceOptions{
				Surface:    toolSurfaceMeta,
				Tools:      []*mcp.Tool{{Name: "gitlab_widget"}},
				Catalog:    catalog,
				MetaRoutes: routes,
			},
			want: map[string]bool{"gitlab_widget.link": true, "gitlab_widget.tag": false, "gitlab_widget.unlink": true},
		},
		{
			name: "individual from the catalog",
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceIndividual,
				Tools: []*mcp.Tool{
					{Name: "gitlab_widget_link", InputSchema: served},
					{Name: "gitlab_widget_tag", InputSchema: served},
				},
				Catalog:     catalog,
				ToolActions: map[string][]string{"gitlab_widget_link": {"widget.link"}, "gitlab_widget_tag": {"widget.tag"}},
			},
			want: map[string]bool{"gitlab_widget_link": true, "gitlab_widget_tag": false},
		},
		{
			// One runs an action the catalog does not hold, the other runs two,
			// so neither has one action to read, and each is read from its own
			// input schema.
			name: "individual outside the catalog",
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceIndividual,
				Tools: []*mcp.Tool{
					{Name: "gitlab_widget_link", InputSchema: selector("oneOf")},
					{Name: "gitlab_widget_tag", InputSchema: selector("anyOf")},
				},
				Catalog:     catalog,
				ToolActions: map[string][]string{"gitlab_widget_link": {"widget.missing"}, "gitlab_widget_tag": {"widget.link", "widget.tag"}},
			},
			want: map[string]bool{"gitlab_widget_link": true, "gitlab_widget_tag": false},
		},
	}
	for _, surface := range surfaces {
		t.Run(surface.name, func(t *testing.T) {
			session := toolManifestSession(t, surface.opts)
			entries := make(map[string]ToolSurfaceEntry)
			for _, entry := range readToolManifest(t, session, "gitlab://tools").Entries {
				entries[entry.ID] = entry
			}
			for id, want := range surface.want {
				entry, ok := entries[id]
				if !ok {
					t.Errorf("manifest has no entry %s among %d", id, len(entries))
					continue
				}
				if len(entry.RequiredParamsAnyOf) != 2 {
					t.Errorf("%s required_params_any_of = %v, want the two groups", id, entry.RequiredParamsAnyOf)
				}
				if entry.ExclusiveGroups != want {
					t.Errorf("%s required_params_exclusive = %t, want %t", id, entry.ExclusiveGroups, want)
				}
				if detail := readToolDetail(t, session, "gitlab://tools/"+id); detail.ExclusiveGroups != want {
					t.Errorf("%s detail required_params_exclusive = %t, want %t", id, detail.ExclusiveGroups, want)
				}
			}
		})
	}
}

// TestToolManifest_RequiredParams_AgreeWithFind verifies that the manifest
// and gitlab_find_action name the same requirements for every action of the
// Ultimate catalog, self-managed and GitLab.com: the same params every call
// needs and the same alternative groups, in the same order. Find used to fold
// every alternative into its required list (issue 1175), so a model reading
// the manifest and one reading find were told two different things about one
// call. Both now read actioncatalog's rule, and this holds that both apply it
// to the same schema, the action's route input schema.
func TestToolManifest_RequiredParams_AgreeWithFind(t *testing.T) {
	for _, instance := range []struct {
		name string
		url  string
	}{
		{name: "self-managed"},
		{name: "gitlab.com", url: "https://gitlab.com"},
	} {
		t.Run(instance.name, func(t *testing.T) {
			catalog := ultimateSurfaceCatalog(t, instance.url)
			actions := catalog.Actions()
			ids := make([]string, 0, len(actions))
			for _, action := range actions {
				ids = append(ids, string(action.ID))
			}
			_, described, err := dynamictools.NewRegistryFromCatalog(catalog).Describe(t.Context(), nil, dynamictools.DescribeInput{Actions: ids})
			if err != nil {
				t.Fatalf("Describe() error = %v", err)
			}
			byID := make(map[string]dynamictools.ActionDescription, len(described.Actions))
			for _, description := range described.Actions {
				byID[description.ID] = description
			}
			for _, action := range actions {
				found, ok := byID[string(action.ID)]
				if !ok {
					t.Errorf("find described no %s", action.ID)
					continue
				}
				checkFindAgreesWithManifest(t, action, found)
			}
		})
	}
}

// ultimateSurfaceCatalog builds the Ultimate catalog with the standalone
// actions for a self-managed instance, or for the instance at url.
func ultimateSurfaceCatalog(t *testing.T, url string) *actioncatalog.Catalog {
	t.Helper()
	var client *gitlabclient.Client
	if url != "" {
		var err error
		if client, err = gitlabclient.NewClientWithToken(url, "test-token", false); err != nil {
			t.Fatalf("NewClientWithToken(%s) error = %v", url, err)
		}
	}
	catalog, err := gitlabtools.BuildActionCatalog(client, gitlabtools.ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog: %v", err)
	}
	if catalog, err = dynamictools.AddStandaloneCatalog(catalog, client, dynamictools.StandaloneOptions{}); err != nil {
		t.Fatalf("AddStandaloneCatalog: %v", err)
	}
	return catalog
}

// checkFindAgreesWithManifest holds one action's find description to the
// requirements the manifest derives from the same route schema.
func checkFindAgreesWithManifest(t *testing.T, action actioncatalog.Action, found dynamictools.ActionDescription) {
	t.Helper()
	if want := paramNames(manifestRequiredParams(action.Route.InputSchema)); !slices.Equal(found.RequiredParams, want) {
		t.Errorf("%s: find required_params = %v, manifest = %v", action.ID, found.RequiredParams, want)
	}
	groups := manifestAlternativeRequiredParams(action.Route.InputSchema)
	want := make([][]string, 0, len(groups))
	for _, group := range groups {
		want = append(want, paramNames(group))
	}
	if !slices.EqualFunc(found.RequiredParamsAnyOf, want, slices.Equal[[]string]) {
		t.Errorf("%s: find required_params_any_of = %v, manifest = %v", action.ID, found.RequiredParamsAnyOf, want)
	}
	if exclusive := exclusiveGroupsFromInputSchema(action.Route.InputSchema); found.ExclusiveGroups != exclusive {
		t.Errorf("%s: find required_params_exclusive = %t, manifest = %t", action.ID, found.ExclusiveGroups, exclusive)
	}
}

// paramNames returns the names of typed params, in order.
func paramNames(params []ToolSurfaceRequiredParam) []string {
	names := make([]string, 0, len(params))
	for _, param := range params {
		names = append(names, param.Name)
	}
	return names
}

// renderParams flattens typed params to "name:type" (type omitted when
// empty), comma-joined, for compact table expectations.
func renderParams(params []ToolSurfaceRequiredParam) string {
	parts := make([]string, 0, len(params))
	for _, param := range params {
		if param.Type == "" {
			parts = append(parts, param.Name)
			continue
		}
		parts = append(parts, param.Name+":"+param.Type)
	}
	return strings.Join(parts, ",")
}

// TestDynamicParameterGuidanceEntry_CoversAllFields verifies the per-entry
// projection includes every populated field of toolutil.ParameterGuidance
// (semantic_role, value_source, common_confusions, example_binding) and
// omits empty ones to keep the model-facing guidance compact.
func TestDynamicParameterGuidanceEntry_CoversAllFields(t *testing.T) {
	tests := []struct {
		name           string
		item           toolutil.ParameterGuidance
		wantKeys       []string
		wantAbsentKeys []string
	}{
		{
			name: "all fields populated",
			item: toolutil.ParameterGuidance{
				SemanticRole:     "project_id",
				ValueSource:      "from URL or numeric ID",
				CommonConfusions: []string{"namespace_id", "group_id"},
				ExampleBinding:   `params.project_id:"group/project"`,
			},
			wantKeys:       []string{"semantic_role", "value_source", "common_confusions", "example_binding"},
			wantAbsentKeys: nil,
		},
		{
			name: "only semantic role",
			item: toolutil.ParameterGuidance{
				SemanticRole: "branch_name",
			},
			wantKeys:       []string{"semantic_role"},
			wantAbsentKeys: []string{"value_source", "common_confusions", "example_binding"},
		},
		{
			name: "only example binding",
			item: toolutil.ParameterGuidance{
				ExampleBinding: `params.ref:"main"`,
			},
			wantKeys:       []string{"example_binding"},
			wantAbsentKeys: []string{"semantic_role", "value_source", "common_confusions"},
		},
		{
			name:           "all fields empty produces empty entry",
			item:           toolutil.ParameterGuidance{},
			wantKeys:       nil,
			wantAbsentKeys: []string{"semantic_role", "value_source", "common_confusions", "example_binding"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := dynamicParameterGuidanceEntry(tt.item)
			if tt.wantKeys == nil {
				if len(entry) != 0 {
					t.Fatalf("entry = %+v, want empty map for all-empty input", entry)
				}
				return
			}
			for _, key := range tt.wantKeys {
				if _, ok := entry[key]; !ok {
					t.Errorf("entry missing key %q: %+v", key, entry)
				}
			}
			for _, key := range tt.wantAbsentKeys {
				if _, ok := entry[key]; ok {
					t.Errorf("entry should not include key %q: %+v", key, entry)
				}
			}
		})
	}
}

// TestDynamicParameterGuidance_ProjectsPopulatedEntries verifies the
// guidance map table-driven: populated entries survive, all-empty entries
// are dropped, and an action with no guidance yields nil so the schema
// omits the block entirely.
func TestDynamicParameterGuidance_ProjectsPopulatedEntries(t *testing.T) {
	tests := []struct {
		name     string
		guidance map[string]toolutil.ParameterGuidance
		want     []string
		absent   []string
		wantNil  bool
	}{
		{
			name: "populated entries survive, empty entries are dropped",
			guidance: map[string]toolutil.ParameterGuidance{
				"project_id":   {SemanticRole: "project_id", ExampleBinding: `params.project_id:"group/project"`},
				"unused_param": {},
				"branch":       {SemanticRole: "branch_name"},
			},
			want:   []string{"project_id", "branch"},
			absent: []string{"unused_param"},
		},
		{name: "no guidance yields nil", guidance: nil, wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action := actioncatalog.Action{Name: "create", Route: toolutil.ActionRoute{ParameterGuidance: tt.guidance}}
			got := dynamicParameterGuidance(action)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("dynamicParameterGuidance() = %+v, want nil", got)
				}
				return
			}
			for _, name := range tt.want {
				if _, ok := got[name]; !ok {
					t.Errorf("guidance missing populated entry %q: %+v", name, got)
				}
			}
			for _, name := range tt.absent {
				if _, ok := got[name]; ok {
					t.Errorf("guidance should drop entry %q with no populated fields: %+v", name, got)
				}
			}
		})
	}
}

// TestEnrichDynamicSchema_GuidanceAndDestructive names both enrichment
// scenarios as subtests: the guidance/destructive/confirmation markers
// reach the served gitlab://tools/{id} detail, and an action without
// guidance or destructiveness omits every marker.
func TestEnrichDynamicSchema_GuidanceAndDestructive(t *testing.T) {
	t.Run("attaches through the served detail", func(t *testing.T) {
		catalog := actioncatalog.NewCatalog()
		group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget", BaseDomain: "widget"})
		group.SetAction(actioncatalog.Action{
			Name: "remove",
			Route: toolutil.ActionRoute{
				Destructive: true,
				ParameterGuidance: map[string]toolutil.ParameterGuidance{
					"project_id": {
						SemanticRole:   "project_id",
						ExampleBinding: `params.project_id:"group/project"`,
					},
				},
			},
		})
		if err := catalog.AddGroup(group); err != nil {
			t.Fatalf("AddGroup() error = %v", err)
		}

		// Read through the served surface: the enriched schema must reach the
		// gitlab://tools/{id} detail, not only the enrichment function.
		session := toolManifestSession(t, ToolSurfaceResourceOptions{
			Surface: toolSurfaceDynamic,
			Tools:   []*mcp.Tool{{Name: "gitlab_execute_action", Title: "Execute"}},
			Catalog: catalog,
		})
		detail := readToolDetail(t, session, "gitlab://tools/widget.remove")
		schema, ok2 := detail.InputSchema.(map[string]any)
		if !ok2 {
			t.Fatalf("detail input_schema = %T, want an enriched schema object", detail.InputSchema)
		}

		guidance, ok := schema["x_parameter_guidance"].(map[string]any)
		if !ok {
			t.Fatalf("schema missing x_parameter_guidance: %+v", schema)
		}
		entry, ok := guidance["project_id"].(map[string]any)
		if !ok {
			t.Fatalf("x_parameter_guidance missing project_id: %+v", guidance)
		}
		if entry["semantic_role"] != "project_id" {
			t.Errorf("semantic_role = %v, want project_id", entry["semantic_role"])
		}
		if entry["example_binding"] != `params.project_id:"group/project"` {
			t.Errorf("example_binding = %v, want quoted project ID", entry["example_binding"])
		}

		if got, exists := schema["x_destructive"].(bool); !exists || !got {
			t.Errorf("x_destructive = %v, want true", schema["x_destructive"])
		}
		confirmation, ok := schema["x_confirmation"].(map[string]any)
		if !ok || confirmation["location"] != "gitlab_execute_action.confirm" {
			t.Errorf("x_confirmation = %+v, want confirm guidance", schema["x_confirmation"])
		}
	})

	t.Run("omits markers when absent", func(t *testing.T) {
		action := actioncatalog.Action{
			Name: "noop",
			Route: toolutil.ActionRoute{
				Destructive: false,
			},
		}
		schema := map[string]any{"type": "object"}
		enriched := enrichDynamicSchema(schema, action, true)
		if _, ok := enriched["x_parameter_guidance"]; ok {
			t.Errorf("schema should not include x_parameter_guidance when no guidance declared: %+v", enriched)
		}
		if _, ok := enriched["x_destructive"]; ok {
			t.Errorf("schema should not include x_destructive for non-destructive action: %+v", enriched)
		}
	})
}

// Drift guard for the "See also:" clauses in the tool manifest: every
// cross-reference an emitted description carries must resolve to an entry ID
// (or visible tool) of the surface that emitted it.

// fullSurfaceCatalog builds the Ultimate-tier catalog the way the dynamic
// surface does at startup: the canonical actions plus the standalone
// surface tools (interactive elicitation, project discovery, server
// maintenance) — the live manifest lists those too, so a guard that skips
// them is blind to their descriptions.
func fullSurfaceCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog, err := gitlabtools.BuildActionCatalog(nil, gitlabtools.ActionCatalogOptions{
		Enterprise: true,
		IncludeMCP: true,
	})
	if err != nil {
		t.Fatalf("BuildActionCatalog: %v", err)
	}
	withStandalone, err := dynamictools.AddStandaloneCatalog(catalog, nil, dynamictools.StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog: %v", err)
	}
	return withStandalone
}

// TestToolManifest_SeeAlsoReferencesResolve_OnEverySurface builds the full
// Ultimate-tier catalog and, for each tool surface, asserts every "See
// also:" reference in every emitted manifest description names an entry of
// that same surface. 2,072+ references shipped with 36 stale names and no
// alarm before this guard existed.
func TestToolManifest_SeeAlsoReferencesResolve_OnEverySurface(t *testing.T) {
	catalog := fullSurfaceCatalog(t)

	surfaces := []struct {
		name string
		opts ToolSurfaceResourceOptions
	}{
		{
			name: toolSurfaceDynamic,
			opts: ToolSurfaceResourceOptions{
				Surface: toolSurfaceDynamic,
				Tools: []*mcp.Tool{
					{Name: "gitlab_execute_action", Title: "Execute"},
					{Name: "gitlab_find_action", Title: "Find"},
				},
				Catalog: catalog,
			},
		},
		{
			name: toolSurfaceMeta,
			opts: ToolSurfaceResourceOptions{
				Surface:    toolSurfaceMeta,
				Catalog:    catalog,
				MetaRoutes: catalog.ActionMaps(),
			},
		},
		{
			// A restricted meta surface (excluded tools, read-only
			// filtering) emits a subset of routes; a reference rewritten
			// to a hidden action's ID would name an entry that does not
			// exist. Dropping gitlab_project — the most referenced tool —
			// exercises exactly that path.
			name: toolSurfaceMeta + " restricted",
			opts: ToolSurfaceResourceOptions{
				Surface:    toolSurfaceMeta,
				Catalog:    catalog,
				MetaRoutes: withoutRoute(catalog.ActionMaps(), "gitlab_project"),
			},
		},
	}

	for _, surface := range surfaces {
		t.Run(surface.name, func(t *testing.T) {
			snapshot := newToolSurfaceSnapshot(surface.opts)
			valid := make(map[string]bool, len(snapshot.manifest.Entries))
			for _, entry := range snapshot.manifest.Entries {
				valid[entry.ID] = true
			}
			for _, tool := range snapshot.manifest.VisibleTools {
				valid[tool.Name] = true
			}
			assertSeeAlsoResolves(t, snapshot, valid)
		})
	}

	// The individual surface has no snapshot projection to check (its
	// descriptions pass through untouched), but its namespace is where a
	// domain action's clause is written, so every name a domain action's
	// clause references must be a real individual tool, and only a standalone
	// surface tool, whose clause is served on every surface, may name a
	// canonical action ID instead. This is the leg that catches stale
	// hand-written names at their source.
	t.Run(toolSurfaceIndividual, func(t *testing.T) {
		assertIndividualSeeAlsoNames(t, catalog)
	})
}

// assertIndividualSeeAlsoNames holds every action's See-also clause to the
// namespace it is written in: individual tool names for a domain action, and
// canonical IDs as well for a standalone surface tool.
func assertIndividualSeeAlsoNames(t *testing.T, catalog *actioncatalog.Catalog) {
	t.Helper()
	toolNames := make(map[string]bool)
	actionIDs := make(map[string]bool)
	for _, action := range catalog.Actions() {
		actionIDs[string(action.ID)] = true
		if action.IndividualTool.Name != "" {
			toolNames[action.IndividualTool.Name] = true
		}
	}
	for _, action := range catalog.Actions() {
		assertSeeAlsoFormat(t, string(action.ID), action.IndividualTool.Description)
		group, _ := catalog.Group(action.ToolName)
		standalone := isStandaloneSurfaceTool(group.SurfaceKind)
		for _, name := range seeAlsoNames(action.IndividualTool.Description) {
			if toolNames[name] || (standalone && actionIDs[name]) {
				continue
			}
			if actionIDs[name] {
				t.Errorf("action %s references the canonical ID %q in its See-also clause, which only a standalone surface tool writes: name the individual tool, which the manifests rewrite per surface", action.ID, name)
				continue
			}
			t.Errorf("action %s references %q in its See-also clause, but no individual tool or action has that name: fix the spec", action.ID, name)
		}
	}
}

// isStandaloneSurfaceTool reports whether an action belongs to a standalone
// surface tool, a guided flow or a runtime utility, whose one description is
// served verbatim on every surface and so writes its See-also clause in
// canonical IDs; every other action writes its clause in individual tool
// names.
func isStandaloneSurfaceTool(kind actioncatalog.SurfaceKind) bool {
	return kind == actioncatalog.SurfaceKindRuntimeUtility || kind == actioncatalog.SurfaceKindInteractiveUtility
}

// descriptionToolName matches a tool-name-shaped token in a description, as
// cmd/audit_action_ids spells the token its served-prose rule refuses.
var descriptionToolName = regexp.MustCompile(`\bgitlab_[a-z0-9_]+\b`)

// descriptionTokensNamingNoTool are the gitlab_-shaped tokens a description
// may spell because they name no tool, each with what they name instead. It
// holds what cmd/audit_action_ids declares in hintToolExemptions, for the same
// reason: GitLab's own template families are the class.
var descriptionTokensNamingNoTool = map[string]string{
	"gitlab_ci_ymls": "a GitLab template family and API path segment (templates/gitlab_ci_ymls)",
}

// TestToolManifest_ServedDescriptions_NameNoToolOutsideTheirSeeAlsoClause
// holds every individual tool Description the catalog carries to the rule
// cmd/audit_action_ids holds a constant one to: outside its "See also" clause
// it names no gitlab_* tool, and every action ID it spells is a canonical one,
// an alias refused like an ID that resolves nowhere.
//
// gitlab://tools serves a domain action's Description verbatim as its entry's
// description on the dynamic and meta surfaces and rewrites only that clause,
// so a tool name anywhere else reaches two surfaces that do not register the
// tool. The gate reads a Description only where it is a constant, and several
// are assembled when the catalog is built: a switch over the action name in
// deploykeys and deploytokens, a map read in pages, the guided flows' text
// handed in. Putting a tool name back into one of those passed every gate, so
// this test reads what the catalog carries rather than the source that built
// it, and so reads those too.
//
// The catalog is the one cmd/internal/actionids builds: Ultimate, for a
// self-managed instance and for GitLab.com, since Orbit's group is contributed
// only for GitLab.com, with the standalone surface tools added the way the
// dynamic surface adds them.
func TestToolManifest_ServedDescriptions_NameNoToolOutsideTheirSeeAlsoClause(t *testing.T) {
	classes := []struct {
		name   string
		dotcom bool
	}{
		{name: "self-managed", dotcom: false},
		{name: "GitLab.com", dotcom: true},
	}
	for _, class := range classes {
		t.Run(class.name, func(t *testing.T) {
			base, err := gitlabtools.SharedBaseCatalog(class.dotcom, gitlabtools.ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
			if err != nil {
				t.Fatalf("SharedBaseCatalog(%t): %v", class.dotcom, err)
			}
			catalog, err := dynamictools.AddStandaloneCatalog(base, nil, dynamictools.StandaloneOptions{})
			if err != nil {
				t.Fatalf("AddStandaloneCatalog: %v", err)
			}
			ids := newDescriptionIDIndex(catalog.Actions())
			read := 0
			for _, action := range catalog.Actions() {
				if action.IndividualTool.Description == "" {
					continue
				}
				read++
				checkServedDescription(t, action, ids)
			}
			if read == 0 {
				t.Error("no action in the catalog carried a Description, so nothing was read")
			}
		})
	}
}

// checkServedDescription reports what one action's Description names that no
// surface can follow: a tool name outside its See also clause, and a dotted
// token offered as an action ID that is not a canonical one.
func checkServedDescription(t *testing.T, action actioncatalog.Action, ids descriptionIDIndex) {
	t.Helper()
	for _, name := range toolNamesOutsideSeeAlso(action.IndividualTool.Description) {
		t.Errorf("action %s's Description names %s outside its See also clause, which gitlab://tools serves verbatim on the dynamic and meta surfaces: name the canonical action ID there, or move the reference into the clause", action.ID, name)
	}
	for _, id := range ids.unresolved(action.IndividualTool.Description) {
		if canonical, isAlias := ids.aliases[id]; isAlias {
			t.Errorf("action %s's Description names %q, which resolves only as an alias: name the canonical ID %q, which gitlab_find_action publishes", action.ID, id, canonical)
			continue
		}
		t.Errorf("action %s's Description names %q, which resolves to no action", action.ID, id)
	}
}

// TestToolNamesOutsideSeeAlso_OneDescription_ReportsAllButTheClause pins the guard's reading
// of one description, since the tree it runs over is clean and so shows none
// of it: a name inside the clause is passed, one before or after it is
// reported, and a token declared to name no tool is passed wherever it is.
func TestToolNamesOutsideSeeAlso_OneDescription_ReportsAllButTheClause(t *testing.T) {
	const description = "Reversible via gitlab_unban_user. Lists gitlab_ci_ymls templates. See also: gitlab_get_user, gitlab_ban_user. Then gitlab_list_users."
	want := []string{"gitlab_unban_user", "gitlab_list_users"}
	if got := toolNamesOutsideSeeAlso(description); !slices.Equal(got, want) {
		t.Errorf("toolNamesOutsideSeeAlso() = %v, want %v", got, want)
	}
}

// toolNamesOutsideSeeAlso returns the tool names a description spells
// outside its "See also" clause, less the tokens that name no tool.
func toolNamesOutsideSeeAlso(description string) []string {
	var names []string
	outside := actioncatalog.SeeAlsoClause.ReplaceAllString(description, " ")
	for _, name := range descriptionToolName.FindAllString(outside, -1) {
		if _, namesNoTool := descriptionTokensNamingNoTool[name]; !namesNoTool {
			names = append(names, name)
		}
	}
	return names
}

// descriptionActionID matches an action-ID-shaped token, as
// cmd/internal/actionids spells the one its prose rule offers as an ID.
var descriptionActionID = regexp.MustCompile(`\b[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\b`)

// descriptionIDIndex is what a Description's dotted tokens are judged
// against: the canonical IDs, the dotted aliases that resolve to one, and the
// two halves of every canonical ID, which decide whether a token is offered
// as an ID at all, the test cmd/internal/actionids applies to constant prose.
type descriptionIDIndex struct {
	ids     map[string]bool
	aliases map[string]string
	domains map[string]bool
	members map[string]bool
}

// newDescriptionIDIndex indexes the canonical IDs and dotted aliases of
// actions.
func newDescriptionIDIndex(actions []actioncatalog.Action) descriptionIDIndex {
	index := descriptionIDIndex{ids: map[string]bool{}, aliases: map[string]string{}, domains: map[string]bool{}, members: map[string]bool{}}
	for _, action := range actions {
		id := string(action.ID)
		index.ids[id] = true
		if domain, member, found := strings.Cut(id, "."); found {
			index.domains[domain] = true
			index.members[member] = true
		}
		for _, alias := range action.Aliases {
			if strings.Contains(alias, ".") {
				index.aliases[alias] = id
			}
		}
	}
	return index
}

// unresolved returns the tokens description offers as action IDs that are
// not canonical ones, in the order they appear. A token is offered when
// either half is one a canonical ID uses; a .git tail is a repository URL's.
func (index descriptionIDIndex) unresolved(description string) []string {
	var tokens []string
	for _, token := range descriptionActionID.FindAllString(description, -1) {
		domain, member, _ := strings.Cut(token, ".")
		if member == "git" || (!index.domains[domain] && !index.members[member]) || index.ids[token] {
			continue
		}
		if !slices.Contains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

// TestDescriptionIDIndex_Unresolved_OffersOnlyCatalogShapedTokens pins which
// dotted tokens the guard judges, since the tree it runs over is clean: a
// canonical ID passes, a misspelled member or an alias is reported, and a token
// neither of whose halves the catalog uses, or a .git tail, is not offered.
func TestDescriptionIDIndex_Unresolved_OffersOnlyCatalogShapedTokens(t *testing.T) {
	index := newDescriptionIDIndex([]actioncatalog.Action{
		{ID: "access.deploy_key_list_project", Aliases: []string{"gitlab_list_deploy_keys", "access.list_deploy_keys"}},
		{ID: "project.get"},
		{ID: "user.unban"},
	})
	const description = "Use access.deploy_key_list_project, not access.deploy_key_list_projekt or access.list_deploy_keys. Reads go.mod, clones project.git and calls user.unban then user.unban."
	want := []string{"access.deploy_key_list_projekt", "access.list_deploy_keys"}
	if got := index.unresolved(description); !slices.Equal(got, want) {
		t.Errorf("unresolved() = %v, want %v", got, want)
	}
	if got := index.aliases["access.list_deploy_keys"]; got != "access.deploy_key_list_project" {
		t.Errorf("aliases[access.list_deploy_keys] = %q, want the canonical ID it stands for", got)
	}
	if _, indexed := index.aliases["gitlab_list_deploy_keys"]; indexed {
		t.Error("a tool-name alias was indexed as a dotted one")
	}
}

// TestToolManifest_StandaloneSeeAlso_IsKeptInCanonicalIDsOnEverySurface
// holds what each surface's manifest does with the clause a standalone
// surface tool writes in canonical IDs, with each surface assembled the way
// cmd/server assembles it.
//
// The dynamic surface carries the flows and project discovery in its catalog,
// so their entries go through the projection a domain action's clause gets,
// and the canonical IDs map to themselves, which are what
// gitlab_execute_action takes. The meta and individual surfaces register them
// as tools beside a catalog that does not carry them, so their entries are
// direct ones and the description is served verbatim, canonical IDs
// included, which gitlab://tools/{id} resolves on every surface. An earlier
// form of this test built its meta snapshot from the dynamic catalog, which
// carries the flows, and so asserted a meta rewrite the server never makes.
//
// The drift guard above cannot see this half. It checks that every name an
// emitted clause spells resolves, and an index that knew only tool names
// answered a flow's IDs by dropping its clause whole, which left nothing for
// that guard to refuse.
func TestToolManifest_StandaloneSeeAlso_IsKeptInCanonicalIDsOnEverySurface(t *testing.T) {
	withStandalone := fullSurfaceCatalog(t)
	domainCatalog := domainSurfaceCatalog(t)
	var standaloneTools []*mcp.Tool
	for _, spec := range surfaces.StandaloneToolSpecs(nil) {
		standaloneTools = append(standaloneTools, &mcp.Tool{Name: spec.Name, Title: spec.Title, Description: spec.Description})
	}
	dynamic := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic,
		Tools: []*mcp.Tool{
			{Name: "gitlab_execute_action", Title: "Execute"},
			{Name: "gitlab_find_action", Title: "Find"},
		},
		Catalog: withStandalone,
	})
	meta := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface:    toolSurfaceMeta,
		Tools:      standaloneTools,
		Catalog:    domainCatalog,
		MetaRoutes: domainCatalog.ActionMaps(),
	})
	individual := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface: toolSurfaceIndividual,
		Tools:   standaloneTools,
		Catalog: domainCatalog,
	})

	const flowClause = "See also: issue.create, issue.get."
	const discoveryClause = "See also: project.get, server.status, search.projects."
	tests := []struct {
		name     string
		snapshot toolSurfaceSnapshot
		id       string
		want     string
	}{
		{name: "dynamic flow", snapshot: dynamic, id: "interactive.issue_create", want: flowClause},
		{name: "meta flow", snapshot: meta, id: "gitlab_interactive_issue_create", want: flowClause},
		{name: "individual flow", snapshot: individual, id: "gitlab_interactive_issue_create", want: flowClause},
		{name: "dynamic discovery", snapshot: dynamic, id: "discover_project.resolve", want: discoveryClause},
		{name: "meta discovery", snapshot: meta, id: "gitlab_discover_project", want: discoveryClause},
		{name: "individual discovery", snapshot: individual, id: "gitlab_discover_project", want: discoveryClause},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, entry := range tt.snapshot.manifest.Entries {
				if entry.ID != tt.id {
					continue
				}
				if !strings.HasSuffix(entry.Description, tt.want) {
					t.Errorf("entry %s description ends %q, want it to end %q", tt.id, tail(entry.Description, len(tt.want)), tt.want)
				}
				return
			}
			t.Errorf("manifest has no entry %s", tt.id)
		})
	}
}

// domainSurfaceCatalog builds the Ultimate-tier catalog the meta and
// individual surfaces register from: the canonical actions without the
// standalone surface tools, which those surfaces register beside it.
func domainSurfaceCatalog(tb testing.TB) *actioncatalog.Catalog {
	tb.Helper()
	catalog, err := gitlabtools.BuildActionCatalog(nil, gitlabtools.ActionCatalogOptions{
		Enterprise: true,
		IncludeMCP: true,
	})
	if err != nil {
		tb.Fatalf("BuildActionCatalog: %v", err)
	}
	return catalog
}

// toolDetailExamples picks the three entry IDs the tool_detail template's
// description offers as examples, one per surface.
var toolDetailExamples = regexp.MustCompile(`such as (\S+) in dynamic mode, (\S+) in meta mode, or (\S+) in individual mode`)

// TestToolDetailTemplate_ExamplesNameAnEntryOfTheirSurface holds the three
// example IDs the tool_detail template's description gives, as served by a
// registered server, to the entries each surface's manifest actually carries.
// The individual example used to be a verb-first spelling no surface
// registers and no alias resolves, and nothing read the sentence to notice.
func TestToolDetailTemplate_ExamplesNameAnEntryOfTheirSurface(t *testing.T) {
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic,
		Catalog: widgetCatalog(t),
	})
	listed, err := session.ListResourceTemplates(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	var description string
	for _, template := range listed.ResourceTemplates {
		if template.Name == "tool_detail" {
			description = template.Description
		}
	}
	examples := toolDetailExamples.FindStringSubmatch(description)
	if examples == nil {
		t.Fatalf("tool_detail description = %q, want one example per surface", description)
	}

	domainCatalog := domainSurfaceCatalog(t)
	var individualTools []*mcp.Tool
	for _, action := range domainCatalog.Actions() {
		if action.IndividualTool.Name != "" {
			individualTools = append(individualTools, &mcp.Tool{Name: action.IndividualTool.Name})
		}
	}
	snapshots := []struct {
		surface  string
		snapshot toolSurfaceSnapshot
		example  string
	}{
		{toolSurfaceDynamic, newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
			Surface: toolSurfaceDynamic,
			Tools: []*mcp.Tool{
				{Name: "gitlab_execute_action", Title: "Execute"},
				{Name: "gitlab_find_action", Title: "Find"},
			},
			Catalog: fullSurfaceCatalog(t),
		}), examples[1]},
		{toolSurfaceMeta, newToolSurfaceSnapshot(ToolSurfaceResourceOptions{Surface: toolSurfaceMeta, Catalog: domainCatalog, MetaRoutes: domainCatalog.ActionMaps()}), examples[2]},
		{toolSurfaceIndividual, newToolSurfaceSnapshot(ToolSurfaceResourceOptions{Surface: toolSurfaceIndividual, Tools: individualTools, Catalog: domainCatalog}), examples[3]},
	}
	for _, tt := range snapshots {
		t.Run(tt.surface, func(t *testing.T) {
			if _, ok := tt.snapshot.details[tt.example]; !ok {
				t.Errorf("the %s example %q names no entry of the %s manifest", tt.surface, tt.example, tt.surface)
			}
		})
	}
}

// tail is the last n bytes of a text, or all of it when it is shorter.
func tail(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[len(text)-n:]
}

// withoutRoute returns routes with one tool's action map removed,
// modeling a restricted meta surface.
func withoutRoute(routes map[string]toolutil.ActionMap, toolName string) map[string]toolutil.ActionMap {
	delete(routes, toolName)
	return routes
}

// assertSeeAlsoResolves walks every emitted description and requires each
// See-also reference to be a member of the surface's own namespace.
func assertSeeAlsoResolves(t *testing.T, snapshot toolSurfaceSnapshot, valid map[string]bool) {
	t.Helper()
	for _, entry := range snapshot.manifest.Entries {
		assertSeeAlsoFormat(t, entry.ID, entry.Description)
		for _, name := range seeAlsoNames(entry.Description) {
			if !valid[name] {
				t.Errorf("entry %s references %q in its See-also clause, which is not an entry of this surface", entry.ID, name)
			}
		}
	}
}

// seeAlsoNames extracts the referenced names from every "See also:"
// clause in a description — some descriptions carry more than one — using
// the same pattern the projection rewrites.
func seeAlsoNames(description string) []string {
	var names []string
	for _, match := range actioncatalog.SeeAlsoClause.FindAllStringSubmatch(description, -1) {
		names = append(names, strings.Split(match[1], ", ")...)
	}
	return names
}

// assertSeeAlsoFormat requires every "See also:" occurrence to match the
// canonical clause pattern at that exact position. A clause the pattern
// cannot consume — no trailing period, parenthetical annotations, odd
// separators — is invisible to the projection AND to the resolution legs
// of this guard: it is neither rewritten nor dropped nor checked, which
// is exactly how 13 entries shipped unprojected in v2.7.2.
func assertSeeAlsoFormat(t *testing.T, owner, description string) {
	t.Helper()
	if violation, ok := seeAlsoFormatViolation(description); !ok {
		t.Errorf("%s has a See-also clause outside the canonical format (comma-separated names, trailing period): %.120q", owner, violation)
	}
}

// seeAlsoFormatViolation reports the first "See also:" occurrence the
// canonical clause pattern cannot consume, or ok=true when every clause
// conforms. Pure, so the format rules are testable independently of the
// current catalog's metadata.
func seeAlsoFormatViolation(description string) (string, bool) {
	for idx := strings.Index(description, "See also:"); idx >= 0; {
		loc := actioncatalog.SeeAlsoClause.FindStringIndex(description[idx:])
		if loc == nil || loc[0] != 0 {
			return description[idx:], false
		}
		rest := description[idx+loc[1]:]
		next := strings.Index(rest, "See also:")
		if next < 0 {
			return "", true
		}
		idx = idx + loc[1] + next
	}
	return "", true
}

// TestSeeAlsoFormatViolation_RecognizesClauseShapes pins the format rules
// themselves, independent of what the catalog currently contains: the
// shapes that shipped unprojected in v2.7.2 (missing period,
// parenthetical annotations) must be violations, and canonical shapes
// must pass.
func TestSeeAlsoFormatViolation_RecognizesClauseShapes(t *testing.T) {
	tests := []struct {
		name        string
		description string
		wantOK      bool
	}{
		{"no clause at all", "List things. Returns: items.", true},
		{"single canonical clause", "Get a thing. See also: gitlab_thing_list, gitlab_thing_delete.", true},
		{"canonical clause with dotted IDs", "Rewritten form. See also: widget.create, gitlab_widget.get.", true},
		{"multiple canonical clauses", "A. See also: gitlab_a. B. See also: gitlab_b, gitlab_c.", true},
		{"missing trailing period", "Get a thing.\n\nSee also: gitlab_thing_list, gitlab_thing_delete", false},
		{"parenthetical annotation", "Resolve. See also: gitlab_thing_get (full CRUD), gitlab_other (checks).", false},
		{"and separator", "Compare. See also: gitlab_a and gitlab_b.", false},
		{"semicolon separator", "Compare. See also: gitlab_a; gitlab_b.", false},
		{"second clause malformed", "A. See also: gitlab_a. B. See also: gitlab_b, gitlab_c", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violation, ok := seeAlsoFormatViolation(tt.description)
			if ok != tt.wantOK {
				t.Errorf("seeAlsoFormatViolation(%q) ok = %v (violation %q), want %v", tt.description, ok, violation, tt.wantOK)
			}
		})
	}
}

// TestToolManifest_AliasEntriesDeclareAliasOf verifies the three deliberate
// alias pairs in the catalog are declared as such in the dynamic manifest,
// instead of presenting two entries a client cannot tell apart.
func TestToolManifest_AliasEntriesDeclareAliasOf(t *testing.T) {
	catalog := fullSurfaceCatalog(t)
	snapshot := newToolSurfaceSnapshot(ToolSurfaceResourceOptions{
		Surface: toolSurfaceDynamic,
		Tools:   []*mcp.Tool{{Name: "gitlab_execute_action"}, {Name: "gitlab_find_action"}},
		Catalog: catalog,
	})
	aliasOf := make(map[string]string)
	for _, entry := range snapshot.manifest.Entries {
		if entry.AliasOf != "" {
			aliasOf[entry.ID] = entry.AliasOf
		}
	}
	// Exact-set comparison: a new shared individual name would add an
	// unintended alias pair, and a primary declaring alias_of would show
	// up as an extra key — both must fail here, not slip through.
	want := map[string]string{
		"user.me":                 "user.current",
		"repository.file_history": "repository.commit_list",
		"issue.list_group":        "group.issues",
	}
	if !maps.Equal(aliasOf, want) {
		t.Errorf("alias_of map = %v, want exactly %v", aliasOf, want)
	}
}

// TestToolSurfaceSnapshotFor_ShareKeyReusesOneSnapshot verifies the manifest
// snapshot is built once per share key and served to every server that
// registers under it, while options without a key get a private snapshot
// every time.
func TestToolSurfaceSnapshotFor_ShareKeyReusesOneSnapshot(t *testing.T) {
	t.Parallel()

	shared := ToolSurfaceResourceOptions{Surface: toolSurfaceDynamic, ShareKey: "snapshot|" + t.Name()}
	first := toolSurfaceSnapshotFor(shared)
	if first != toolSurfaceSnapshotFor(shared) {
		t.Fatal("two registrations under one share key built two snapshots, want one")
	}
	if cached, ok := sharedToolSurfaceSnapshots.Peek(shared.ShareKey); !ok || cached != first {
		t.Fatal("the shared snapshot is not the cached one")
	}
	private := ToolSurfaceResourceOptions{Surface: toolSurfaceDynamic}
	firstPrivate := toolSurfaceSnapshotFor(private)
	secondPrivate := toolSurfaceSnapshotFor(private)
	if firstPrivate == secondPrivate {
		t.Fatal("options without a share key shared a snapshot")
	}
}

// TestToolManifest_SharedSnapshotServesTheSameBytesAsAPrivateOne is the wire
// proof for the manifest resources. Two servers registered under one share key
// are served the snapshot the first of them built, and a third server with no
// key builds its own from the same catalog: all three answer gitlab://tools
// and gitlab://tools/{id} with the same bytes.
//
// The third server is what makes the first two mean anything. Two servers
// sharing a snapshot trivially answer alike, since they are reading one
// object; only a server that built its own can show that the shared object is
// what a server would have built.
func TestToolManifest_SharedSnapshotServesTheSameBytesAsAPrivateOne(t *testing.T) {
	catalog, err := gitlabtools.BuildActionCatalog(nil, gitlabtools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	options := func(shareKey string) ToolSurfaceResourceOptions {
		return ToolSurfaceResourceOptions{
			Surface:  toolSurfaceDynamic,
			ShareKey: shareKey,
			Catalog:  catalog,
			Tools: []*mcp.Tool{
				{Name: "gitlab_execute_action", Title: "Execute"},
				{Name: "gitlab_find_action", Title: "Find"},
			},
		}
	}
	const detailURI = "gitlab://tools/issue.list"
	// The server with no share key is the reference: it built its own
	// snapshot, so what it answers is what a server answers with no cache
	// behind it at all.
	private := toolManifestSession(t, options(""))
	indexWant := readResourceText(t, private, "gitlab://tools")
	detailWant := readResourceText(t, private, detailURI)
	if !strings.Contains(indexWant, `"issue.list"`) {
		t.Fatalf("gitlab://tools does not list issue.list, so the comparison below proves nothing")
	}

	shareKey := "manifest|" + t.Name()
	shared := map[string]*mcp.ClientSession{
		"first under the share key":  toolManifestSession(t, options(shareKey)),
		"second under the share key": toolManifestSession(t, options(shareKey)),
	}
	for name, session := range shared {
		t.Run(name, func(t *testing.T) {
			if readResourceText(t, session, "gitlab://tools") != indexWant {
				t.Errorf("gitlab://tools from the %s server differs from what a server with no share key serves", name)
			}
			if readResourceText(t, session, detailURI) != detailWant {
				t.Errorf("%s from the %s server differs from what a server with no share key serves", detailURI, name)
			}
		})
	}
}

// TestDynamicActionSchema_SharedRouteDerivesOnce verifies the manifest's
// per-action schema is derived once for an action of a shared catalog, with
// the guidance and the destructive markers in it and the route's own schema
// untouched, and privately for an action nobody shared.
func TestDynamicActionSchema_SharedRouteDerivesOnce(t *testing.T) {
	t.Parallel()

	schema := map[string]any{"type": "object", "properties": map[string]any{"project_id": map[string]any{"type": "string"}}}
	toolutil.ShareSchema(schema)
	action := actioncatalog.Action{
		ID:   "project.delete",
		Name: "delete",
		Route: toolutil.ActionRoute{
			InputSchema:       schema,
			Destructive:       true,
			ParameterGuidance: map[string]toolutil.ParameterGuidance{"project_id": {SemanticRole: "scope_project"}},
		},
	}
	first := dynamicActionSchema(action)
	second := dynamicActionSchema(action)
	if reflect.ValueOf(first).UnsafePointer() != reflect.ValueOf(second).UnsafePointer() {
		t.Fatal("dynamicActionSchema(shared action) built two schemas, want one")
	}
	if first["x_destructive"] != true || first["x_parameter_guidance"] == nil {
		t.Errorf("derived schema = %#v, want the destructive and guidance markers", first)
	}
	if _, leaked := schema["x_destructive"]; leaked {
		t.Fatal("the route's own schema was enriched in place")
	}

	private := action
	private.Route.InputSchema = map[string]any{"type": "object"}
	firstPrivate := dynamicActionSchema(private)
	secondPrivate := dynamicActionSchema(private)
	if reflect.ValueOf(firstPrivate).UnsafePointer() == reflect.ValueOf(secondPrivate).UnsafePointer() {
		t.Fatal("dynamicActionSchema(private action) shared a schema nobody registered")
	}
}

// TestDynamicActionSchema_ConfirmationFollowsTheYOLOSwitch verifies that the
// x_confirmation marker gitlab://tools/{id} serves for a destructive dynamic
// action says what gitlab_execute_action will do with it (issue 1166). Find
// links every result to this resource, so the two have to agree: with the
// switch off the marker sends the model to the user for approval before it
// sets confirm, and with GITLAB_MCP_YOLO_MODE on, or AUTOPILOT while it is
// unset, execute runs the action without confirm and the marker says the
// confirmation is skipped instead of stalling the unattended run on an
// approval nobody gives. The shared route is derived once per state, so the
// schema derived with the switch off is never served with it on, and an
// action with no captured schema follows the switch the same way.
func TestDynamicActionSchema_ConfirmationFollowsTheYOLOSwitch(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{"project_id": map[string]any{"type": "string"}}}
	toolutil.ShareSchema(schema)
	shared := actioncatalog.Action{ID: "project.delete", Name: "delete", Route: toolutil.ActionRoute{InputSchema: schema, Destructive: true}}
	uncaptured := actioncatalog.Action{ID: "project.archive_remove", Name: "archive_remove", Route: toolutil.ActionRoute{Destructive: true}}
	confirmationText := func(t *testing.T, derived map[string]any) string {
		t.Helper()
		confirmation, ok := derived["x_confirmation"].(map[string]any)
		if !ok || confirmation["location"] != "gitlab_execute_action.confirm" {
			t.Fatalf("x_confirmation = %+v, want the top-level confirm location", derived["x_confirmation"])
		}
		text, _ := confirmation["description"].(string)
		return text
	}

	cases := []struct {
		name      string
		yolo      string
		autopilot string
		want      string
		deny      string
	}{
		{name: "neither set asks for approval", want: "after explicit user approval", deny: "skips"},
		{name: "GITLAB_MCP_YOLO_MODE=true says the confirmation is skipped", yolo: "true", want: "skips the confirmation", deny: "approval"},
		{name: "AUTOPILOT=1 with GITLAB_MCP_YOLO_MODE unset says it is skipped", autopilot: "1", want: "skips the confirmation", deny: "approval"},
		{name: "GITLAB_MCP_YOLO_MODE=false over AUTOPILOT=true asks for approval", yolo: "false", autopilot: "true", want: "after explicit user approval", deny: "skips"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITLAB_MCP_YOLO_MODE", tc.yolo)
			t.Setenv("AUTOPILOT", tc.autopilot)

			first := dynamicActionSchema(shared)
			if again := dynamicActionSchema(shared); reflect.ValueOf(again).UnsafePointer() != reflect.ValueOf(first).UnsafePointer() {
				t.Fatal("dynamicActionSchema(shared action) derived twice in one switch state, want once")
			}
			for name, derived := range map[string]map[string]any{"shared": first, "uncaptured": dynamicActionSchema(uncaptured)} {
				t.Run(name, func(t *testing.T) {
					if got := confirmationText(t, derived); !strings.Contains(got, tc.want) || strings.Contains(got, tc.deny) {
						t.Errorf("x_confirmation description = %q, want %q and no %q", got, tc.want, tc.deny)
					}
				})
			}
		})
	}
}

// undreivableWidgetCatalog is a catalog whose individual tool name cannot be
// computed from the action ID, which is the ordinary case rather than a corner
// one: the name is declared per action, and 746 of the 1084 the catalog builds
// do not match gitlab_<domain>_<action>.
func underivableWidgetCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_widget", BaseDomain: "widget"})
	group.SetAction(actioncatalog.Action{
		Name:           "delete",
		Route:          toolutil.ActionRoute{InputSchema: map[string]any{"type": "object"}},
		IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_remove_widget", Title: "Remove Widget", Description: "Remove a widget."},
	})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	return catalog
}

// TestToolManifest_CanonicalActionID_ResolvesOnEverySurface holds the one
// thing everything around the surface depends on: a session handed a canonical
// action ID can look it up, whichever surface it is being served.
//
// The ID is what a card hint and an error hint spell, what a cross-link
// carries, what the documentation teaches and what gitlab_find_action
// publishes. The entries themselves stay keyed per surface, because a listing
// should name the call its reader can make, so before this the ID answered on
// the dynamic surface alone: meta filed the same action under
// gitlab_widget.delete and individual under its tool name.
//
// Deriving the tool name from the ID is not the alternative. The individual
// name is declared, which the fixture makes concrete: widget.delete is served
// by gitlab_remove_widget, and no rule takes one to the other.
//
// What comes back is the surface's own entry, so the answer is the
// translation: the same ID yields the meta tool with an action argument on one
// surface and the individual tool on the other.
func TestToolManifest_CanonicalActionID_ResolvesOnEverySurface(t *testing.T) {
	catalog := underivableWidgetCatalog(t)

	t.Run("meta", func(t *testing.T) {
		session := toolManifestSession(t, ToolSurfaceResourceOptions{
			Surface:    toolSurfaceMeta,
			Tools:      []*mcp.Tool{{Name: "gitlab_widget", Title: "Widget", InputSchema: map[string]any{"type": "object"}}},
			Catalog:    catalog,
			MetaRoutes: catalog.ActionMaps(),
		})

		detail := readToolDetail(t, session, "gitlab://tools/widget.delete")
		if detail.Call.Tool != "gitlab_widget" || detail.Call.Action != "delete" {
			t.Errorf("call = %+v, want the meta tool with its action argument", detail.Call)
		}
	})

	t.Run("individual", func(t *testing.T) {
		session := toolManifestSession(t, ToolSurfaceResourceOptions{
			Surface: toolSurfaceIndividual,
			Tools:   []*mcp.Tool{{Name: "gitlab_remove_widget", Title: "Remove Widget", InputSchema: map[string]any{"type": "object"}}},
			Catalog: catalog,
		})

		detail := readToolDetail(t, session, "gitlab://tools/widget.delete")
		if detail.Call.Tool != "gitlab_remove_widget" {
			t.Errorf("call = %+v, want the individual tool the action is served by", detail.Call)
		}
	})

	t.Run("dynamic", func(t *testing.T) {
		session := toolManifestSession(t, ToolSurfaceResourceOptions{
			Surface: toolSurfaceDynamic,
			Tools:   []*mcp.Tool{{Name: "gitlab_execute_action", Title: "Execute"}},
			Catalog: catalog,
		})

		detail := readToolDetail(t, session, "gitlab://tools/widget.delete")
		if detail.Call.Tool != "gitlab_execute_action" || detail.Call.Action != "widget.delete" {
			t.Errorf("call = %+v, want the dispatcher taking the ID", detail.Call)
		}
	})
}

// TestToolManifest_CanonicalActionID_DoesNotAppearTwiceInAListing holds the
// half of the alias that is easy to lose: it is a second way to LOOK UP an
// entry and never a second entry. A listing that carried both spellings would
// tell a model there are two capabilities where there is one, which is the
// thing a compact surface exists to avoid.
func TestToolManifest_CanonicalActionID_DoesNotAppearTwiceInAListing(t *testing.T) {
	catalog := underivableWidgetCatalog(t)
	session := toolManifestSession(t, ToolSurfaceResourceOptions{
		Surface: toolSurfaceIndividual,
		Tools:   []*mcp.Tool{{Name: "gitlab_remove_widget", Title: "Remove Widget", InputSchema: map[string]any{"type": "object"}}},
		Catalog: catalog,
	})

	manifest := readToolManifest(t, session, "gitlab://tools")
	if manifest.EntryCount != 1 || manifest.Entries[0].ID != "gitlab_remove_widget" {
		t.Fatalf("entries = %+v, want the one entry keyed by the tool this surface registers", manifest.Entries)
	}
}
