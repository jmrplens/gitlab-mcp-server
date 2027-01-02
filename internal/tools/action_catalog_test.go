// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/settings"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestBuildActionCatalog_IncludesBaseEnterpriseAndMCPActions verifies BuildActionCatalog includes base enterprise and MCP actions.
func TestBuildActionCatalog_IncludesBaseEnterpriseAndMCPActions(t *testing.T) {
	t.Run("base", func(t *testing.T) {
		base := mustBuildActionCatalog(t, nil, ActionCatalogOptions{})
		if base.CountGroups() == 0 || base.CountActions() == 0 {
			t.Fatalf("base catalog counts = groups %d actions %d, want non-zero", base.CountGroups(), base.CountActions())
		}
		if _, ok := base.Action("project.list"); !ok {
			t.Fatal("base catalog missing project.list")
		}
		if _, ok := base.Action("server.status"); ok {
			t.Fatal("base catalog contains server.status without IncludeMCP")
		}
	})

	t.Run("mcp", func(t *testing.T) {
		withMCP := mustBuildActionCatalog(t, nil, ActionCatalogOptions{IncludeMCP: true})
		if _, ok := withMCP.Action("server.status"); !ok {
			t.Fatal("MCP catalog missing server.status")
		}
	})

	t.Run("enterprise", func(t *testing.T) {
		base := mustBuildActionCatalog(t, nil, ActionCatalogOptions{})
		enterprise := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true})
		if enterprise.CountActions() <= base.CountActions() {
			t.Fatalf("enterprise action count = %d, want greater than base %d", enterprise.CountActions(), base.CountActions())
		}
	})
}

// TestBuildActionCatalog_DoesNotUseMetaRegistrationCapture verifies BuildActionCatalog does not use meta registration capture.
func TestBuildActionCatalog_DoesNotUseMetaRegistrationCapture(t *testing.T) {
	source, err := os.ReadFile("action_catalog.go")
	if err != nil {
		t.Fatalf("ReadFile(action_catalog.go) error = %v", err)
	}
	for _, forbidden := range []string{"CaptureMetaToolDefinitions", "registerAllMetaGroups("} {
		t.Run(forbidden, func(t *testing.T) {
			if strings.Contains(string(source), forbidden) {
				t.Fatalf("action_catalog.go contains %q; catalog construction must use ActionSpec groups directly", forbidden)
			}
		})
	}
}

// TestBuildActionCatalog_CapturesInlineAndDelegatedGroups verifies BuildActionCatalog captures inline and delegated groups.
func TestBuildActionCatalog_CapturesInlineAndDelegatedGroups(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true})

	for _, actionID := range []string{"project.list", "search.code", "runner.list"} {
		t.Run(actionID, func(t *testing.T) {
			if _, ok := catalog.Action(actioncatalog.ActionID(actionID)); !ok {
				t.Fatalf("catalog missing %s", actionID)
			}
		})
	}
}

// TestBuildActionCatalog_KeyBuilderRoutes verifies that representative split
// meta builders preserve catalog metadata. It builds the enterprise catalog and
// checks expected tool names, derived action IDs and domains, destructive flags,
// schema URIs, and input schemas so future builder moves cannot silently weaken
// the canonical action catalog.
func TestBuildActionCatalog_KeyBuilderRoutes(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true})

	testCases := []struct {
		name        string
		toolName    string
		actionName  string
		destructive bool
	}{
		{name: "source project list", toolName: "gitlab_project", actionName: "list"},
		{name: "source repository file delete", toolName: "gitlab_repository", actionName: "file_delete", destructive: true},
		{name: "collaboration merge request merge", toolName: "gitlab_merge_request", actionName: "merge", destructive: true},
		{name: "delivery package download", toolName: "gitlab_package", actionName: "download"},
		{name: "admin access token revoke", toolName: "gitlab_access", actionName: "token_project_revoke", destructive: true},
		{name: "admin group list", toolName: "gitlab_group", actionName: "list"},
		{name: "enterprise vulnerability list", toolName: "gitlab_vulnerability", actionName: "list"},
		{name: "enterprise geo delete", toolName: "gitlab_geo", actionName: "delete", destructive: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			group, ok := catalog.Group(tc.toolName)
			if !ok {
				t.Fatalf("catalog missing group %s", tc.toolName)
			}
			if group.ToolName != tc.toolName {
				t.Fatalf("group.ToolName = %q, want %q", group.ToolName, tc.toolName)
			}

			action, ok := group.Actions[tc.actionName]
			if !ok {
				t.Fatalf("%s missing action %s", tc.toolName, tc.actionName)
			}
			wantDomain := actioncatalog.DomainFromToolName(tc.toolName)
			wantID := actioncatalog.ActionID(wantDomain + "." + tc.actionName)
			if action.ID != wantID {
				t.Fatalf("action.ID = %q, want %q", action.ID, wantID)
			}
			if action.Domain != wantDomain {
				t.Fatalf("action.Domain = %q, want %q", action.Domain, wantDomain)
			}
			if action.Route.Destructive != tc.destructive {
				t.Fatalf("action.Route.Destructive = %v, want %v", action.Route.Destructive, tc.destructive)
			}
			wantSchemaURI := toolutil.MetaSchemaURI(tc.toolName, tc.actionName)
			if action.SchemaURI != wantSchemaURI {
				t.Fatalf("action.SchemaURI = %q, want %q", action.SchemaURI, wantSchemaURI)
			}
			if action.Route.InputSchema == nil {
				t.Fatal("action.Route.InputSchema is nil")
			}
		})
	}
}

// TestBuildActionCatalog_EnterpriseAndGitLabDotComGates verifies catalog gating
// for base, enterprise, and GitLab.com enterprise surfaces. It compares action
// presence across those catalogs so enterprise-only routes and GitLab.com-only
// Orbit routes remain registered only for the intended surfaces.
func TestBuildActionCatalog_EnterpriseAndGitLabDotComGates(t *testing.T) {
	base := mustBuildActionCatalog(t, nil, ActionCatalogOptions{})
	enterprise := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true})
	gitLabDotComEnterprise := mustBuildActionCatalog(t, newGitLabDotComClient(t), ActionCatalogOptions{Enterprise: true})

	for _, actionID := range []actioncatalog.ActionID{
		"merge_train.list_project",
		"audit_event.list_instance",
		"dora_metrics.project",
		"dependency.list",
		"vulnerability.list",
		"security_finding.list",
		"project.push_rule_get",
		"group.epic_list",
		"issue.iteration_list_project",
	} {
		t.Run(string(actionID), func(t *testing.T) {
			assertCatalogMissingAction(t, base, actionID)
			assertCatalogHasAction(t, enterprise, actionID)
			assertCatalogHasAction(t, gitLabDotComEnterprise, actionID)
		})
	}

	// The Orbit reads, which this server serves on GitLab.com alone (issue
	// 1225), and the eight group credentials inventory routes, which exist on
	// GitLab.com alone (ee/lib/api/manage/groups.rb answers not_found! unless
	// the GitLab.com SaaS feature group_credentials_inventory is available,
	// issue 2002).
	for _, actionID := range []actioncatalog.ActionID{
		"orbit.status", "orbit.dsl",
		"group.credential_list_pats", "group.credential_list_ssh_keys",
		"group.credential_revoke_pat", "group.credential_delete_ssh_key",
		"group.credential_list_resource_tokens", "group.credential_revoke_resource_token",
		"group.credential_rotate_resource_token", "group.credential_rotate_pat",
	} {
		t.Run(string(actionID), func(t *testing.T) {
			assertCatalogMissingAction(t, base, actionID)
			assertCatalogMissingAction(t, enterprise, actionID)
			assertCatalogHasAction(t, gitLabDotComEnterprise, actionID)
		})
	}
}

// TestBuildMCPActionGroup_IsReadOnlyDiagnostics pins what gitlab_server is.
//
// It is diagnostics and nothing else. The group used to gain check_update and
// apply_update when a self-updater was configured, and apply_update was this
// server's only destructive action that acted on the machine rather than on
// GitLab. Both are gone with the self-update subsystem, so a group that grew a
// mutating action again would be a surprise worth failing on.
func TestBuildMCPActionGroup_IsReadOnlyDiagnostics(t *testing.T) {
	group := BuildMCPActionGroup(nil)
	for _, want := range []string{"status", "health_check"} {
		t.Run(want, func(t *testing.T) {
			if _, ok := group.Actions[want]; !ok {
				t.Errorf("BuildMCPActionGroup is missing the %s action", want)
			}
		})
	}
	if len(group.Actions) != 2 {
		t.Errorf("gitlab_server carries %d actions, want only status and health_check: %v",
			len(group.Actions), group.Actions)
	}
	if !group.ReadOnly {
		t.Error("gitlab_server is not marked read-only; it reaches nothing that mutates")
	}
	if group.ToolName != "gitlab_server" || group.Description == "" || len(group.Icons) == 0 {
		t.Fatalf("BuildMCPActionGroup metadata = %+v, want tool name, description, and icons", group)
	}
}

// TestBuildActionCatalog_UsesCanonicalActionSpecs verifies BuildActionCatalog uses canonical action specs.
func TestBuildActionCatalog_UsesCanonicalActionSpecs(t *testing.T) {
	spec := toolutil.NewActionSpec("list", testCatalogActionRoute("search"), toolutil.ActionSpecOptions{
		Aliases:           []string{"group.search"},
		Tags:              []string{"Group"},
		Usage:             "Use to list groups with optional search filtering.",
		RelatedActions:    []string{"group.get"},
		ParameterGuidance: map[string]toolutil.ParameterGuidance{"search": {SemanticRole: "group_search_query"}},
		ReadOnly:          true,
		Idempotent:        true,
		OpenWorld:         true,
		OwnerPackage:      "groups",
		IndividualTool:    toolutil.IndividualToolSpec{Name: "gitlab_group_list", Title: "List groups"},
	})

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{{ToolName: "gitlab_group", Actions: []toolutil.ActionSpec{spec}}}})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	action, ok := catalog.Action("group.list")
	if !ok {
		t.Fatal("catalog missing group.list")
	}
	if action.Usage != "Use to list groups with optional search filtering." || action.OwnerPackage != "groups" {
		t.Fatalf("action metadata = %+v, want spec metadata", action)
	}
	if !slices.Contains(action.Aliases, "group.search") || !slices.Contains(action.Tags, "group") || !slices.Contains(action.RelatedActions, "group.get") {
		t.Fatalf("action search metadata = aliases %+v tags %+v related %+v", action.Aliases, action.Tags, action.RelatedActions)
	}
	if action.Route.ParameterGuidance["search"].SemanticRole != "group_search_query" {
		t.Fatalf("route guidance = %+v, want spec guidance", action.Route.ParameterGuidance)
	}
}

// TestBuildActionCatalog_UsesCollectedActionSpecGuidance verifies BuildActionCatalog uses collected action spec guidance.
func TestBuildActionCatalog_UsesCollectedActionSpecGuidance(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{})
	action, ok := catalog.Action("job.token_scope_remove_project")
	if !ok {
		t.Fatal("catalog missing job.token_scope_remove_project")
	}
	if !action.SpecBacked {
		t.Fatal("job.token_scope_remove_project is not spec-backed")
	}
	guidance := action.Route.ParameterGuidance
	if guidance["project_id"].SemanticRole != "scope_owner_project" {
		t.Fatalf("project_id guidance = %+v, want canonical spec guidance", guidance["project_id"])
	}
	if guidance["target_project_id"].SemanticRole != "target_project" {
		t.Fatalf("target_project_id guidance = %+v, want canonical spec guidance", guidance["target_project_id"])
	}
}

// TestBuildActionCatalog_ExplicitSpecOverridesCatalogRoute verifies BuildActionCatalog when explicit spec overrides catalog route.
func TestBuildActionCatalog_ExplicitSpecOverridesCatalogRoute(t *testing.T) {
	spec := toolutil.NewActionSpec("token_scope_add_project", testCatalogActionRoute("project_id"), toolutil.ActionSpecOptions{
		ParameterGuidance: map[string]toolutil.ParameterGuidance{"project_id": {SemanticRole: "spec_scope_project"}},
	})

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{{ToolName: "gitlab_job", Actions: []toolutil.ActionSpec{spec}}}})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	action, ok := catalog.Action("job.token_scope_add_project")
	if !ok {
		t.Fatal("catalog missing job.token_scope_add_project")
	}
	guidance := action.Route.ParameterGuidance
	if guidance["project_id"].SemanticRole != "spec_scope_project" {
		t.Fatalf("project_id guidance = %+v, want spec guidance", guidance["project_id"])
	}
}

// TestBuildActionCatalog_AcceptsExplicitSpecGroupActions verifies BuildActionCatalog accepts explicit spec group actions.
func TestBuildActionCatalog_AcceptsExplicitSpecGroupActions(t *testing.T) {
	spec := toolutil.NewActionSpec("not_captured", testCatalogActionRoute("project_id"), toolutil.ActionSpecOptions{})

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{{ToolName: "gitlab_project", Actions: []toolutil.ActionSpec{spec}}}})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	if _, ok := catalog.Action("project.not_captured"); !ok {
		t.Fatal("catalog missing project.not_captured")
	}
}

// TestBuildActionCatalog_DuplicateMCPGroupReturnsContext verifies IncludeMCP
// reports duplicate server-group registration with MCP action context.
func TestBuildActionCatalog_DuplicateMCPGroupReturnsContext(t *testing.T) {
	spec := toolutil.NewActionSpec("custom_status", testCatalogActionRoute(), toolutil.ActionSpecOptions{})

	_, err := BuildActionCatalog(nil, ActionCatalogOptions{
		IncludeMCP: true,
		SpecGroups: []ActionSpecGroup{{
			ToolName:    "gitlab_server",
			Description: "Custom server group.",
			Actions:     []toolutil.ActionSpec{spec},
		}},
	})
	if err == nil {
		t.Fatal("expected duplicate MCP group error")
	}
	if !strings.Contains(err.Error(), "add MCP action group") {
		t.Fatalf("BuildActionCatalog() error = %v, want MCP group context", err)
	}
}

// TestBuildActionCatalog_ActionSpecMapErrorReturnsContext verifies invalid
// explicit actions fail with the group context that names them.
func TestBuildActionCatalog_ActionSpecMapErrorReturnsContext(t *testing.T) {
	_, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{{
		ToolName: "gitlab_invalid",
		Actions:  []toolutil.ActionSpec{{Name: ""}},
	}}})
	if err == nil {
		t.Fatal("expected invalid action spec error")
	}
	if !strings.Contains(err.Error(), `build catalog group "gitlab_invalid"`) {
		t.Fatalf("BuildActionCatalog() error = %v, want group context", err)
	}
}

// TestPruneSchemaProperties_ShapesTheSchemaCanTake covers the three shapes a
// JSON Schema object reaches the tier pruner in, which are not one shape.
//
// A required list is `[]string` when it comes from this repository's own
// literals and `[]any` when the schema was round-tripped through JSON, and the
// pruner has to remove a dropped name from either, or a Free instance advertises
// a required parameter it has just taken out of the properties. A schema with no
// properties at all is the third: nothing is dropped and nothing may be
// invented, and the clone still carries the rest of the schema.
func TestPruneSchemaProperties_ShapesTheSchemaCanTake(t *testing.T) {
	drop := map[string]bool{"secret": true}

	t.Run("a required list decoded from JSON", func(t *testing.T) {
		pruned := pruneSchemaProperties(map[string]any{
			"type":       "object",
			"properties": map[string]any{"secret": map[string]any{"type": "string"}, "kept": map[string]any{"type": "string"}},
			"required":   []any{"secret", "kept"},
		}, drop, false)

		properties, _ := pruned["properties"].(map[string]any)
		if _, present := properties["secret"]; present {
			t.Error("the dropped property is still advertised")
		}
		if !slices.Equal(pruned["required"].([]any), []any{"kept"}) {
			t.Errorf("required = %v, want only the property that survived", pruned["required"])
		}
	})

	t.Run("a required list written as strings", func(t *testing.T) {
		pruned := pruneSchemaProperties(map[string]any{
			"type":       "object",
			"properties": map[string]any{"secret": map[string]any{"type": "string"}, "kept": map[string]any{"type": "string"}},
			"required":   []string{"secret", "kept"},
		}, drop, false)

		if !slices.Equal(pruned["required"].([]string), []string{"kept"}) {
			t.Errorf("required = %v, want only the property that survived", pruned["required"])
		}
	})

	t.Run("a property below an object and in the entries of a list", func(t *testing.T) {
		object := func() map[string]any {
			return map[string]any{
				"type":       "object",
				"properties": map[string]any{"secret": map[string]any{"type": "string"}, "kept": map[string]any{"type": "string"}},
				"required":   []any{"secret", "kept"},
			}
		}
		schema := map[string]any{"properties": map[string]any{
			"filters": object(), "rows": map[string]any{"type": "array", "items": object()}, "secret": object(),
		}}
		pruned := pruneSchemaProperties(schema, map[string]bool{"filters.secret": true, "rows[].secret": true}, false)

		kept := map[string]any{
			"type": "object", "properties": map[string]any{"kept": map[string]any{"type": "string"}}, "required": []any{"kept"},
		}
		want := map[string]any{"properties": map[string]any{
			"filters": kept, "rows": map[string]any{"type": "array", "items": kept}, "secret": object(),
		}}
		if !reflect.DeepEqual(pruned, want) {
			t.Errorf("pruned = %v, want %v", pruned, want)
		}
		if properties := asMap(schema["properties"]); !reflect.DeepEqual(properties["filters"], object()) || !reflect.DeepEqual(asMap(properties["rows"])["items"], object()) {
			t.Errorf("schema = %v, want the shared schema left as it was", schema)
		}
	})

	t.Run("a value of a closed list", func(t *testing.T) {
		list := func(values ...any) map[string]any {
			return map[string]any{"properties": map[string]any{
				"fields": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": values}},
			}}
		}
		schema := list("weight", "title", "color")
		pruned := pruneSchemaProperties(schema, map[string]bool{
			toolutil.ListValuePath("fields", "weight"): true, toolutil.ListValuePath("fields", "color"): true,
			toolutil.ListValuePath("others", "title"): true,
		}, false)

		if want := list("title"); !reflect.DeepEqual(pruned, want) {
			t.Errorf("pruned = %v, want %v", pruned, want)
		}
		if whole := list("weight", "title", "color"); !reflect.DeepEqual(schema, whole) {
			t.Errorf("schema = %v, want the shared schema left as it was", schema)
		}
	})

	t.Run("a schema with no properties", func(t *testing.T) {
		pruned := pruneSchemaProperties(map[string]any{"type": "object"}, drop, true)

		if _, present := pruned["properties"]; present {
			t.Errorf("pruned = %v, want no properties key invented for a schema that had none", pruned)
		}
		if pruned["type"] != "object" {
			t.Errorf("pruned = %v, want the rest of the schema carried over", pruned)
		}
		if pruned["additionalProperties"] != true {
			t.Errorf("pruned = %v, want the lenient output form to accept the higher-tier keys the instance still sends", pruned)
		}
	})
}

// TestPruneSchemaProperties_AValueOfAParam_LeavesItsListAndItsText verifies
// that a value left out goes from the closed list of its param, at the root or
// below an object, and from the choices the description writes, that the shared
// schema is not written to, and that a param with no closed list stays as it
// was.
func TestPruneSchemaProperties_AValueOfAParam_LeavesItsListAndItsText(t *testing.T) {
	t.Run("a value of a param, and the choice its description writes", func(t *testing.T) {
		closed := func(description string, values ...any) map[string]any {
			return map[string]any{"properties": map[string]any{
				"level": map[string]any{"type": "integer", "enum": values, "description": description},
				"link":  map[string]any{"properties": map[string]any{"type": map[string]any{"enum": []any{"RELATED"}}}},
			}}
		}
		schema := closed("Role: 5=Minimal access (only on a top-level group), 10=Guest, 15=Planner", 5, 10, float64(15))
		asMap(asMap(asMap(schema["properties"])["link"])["properties"])["type"] = map[string]any{"enum": []any{"RELATED", "BLOCKS"}}
		pruned := pruneSchemaProperties(schema, map[string]bool{
			toolutil.ValuePath("level", "5"): true, toolutil.ValuePath("level", "15"): true,
			toolutil.ValuePath("link.type", "BLOCKS"): true, toolutil.ValuePath("other", "10"): true,
		}, false)

		if want := closed("Role: 10=Guest, 15=Planner", 10); !reflect.DeepEqual(pruned, want) {
			t.Errorf("pruned = %v, want %v", pruned, want)
		}
		if got := asMap(asMap(schema["properties"])["level"])["enum"]; !reflect.DeepEqual(got, []any{5, 10, float64(15)}) {
			t.Errorf("the shared schema now offers %v, want it left as it was", got)
		}
	})

	t.Run("a value of a param that closes no list", func(t *testing.T) {
		schema := map[string]any{"properties": map[string]any{"slug": map[string]any{"type": "string", "description": "github=x, "}}}
		if pruned := pruneSchemaProperties(schema, map[string]bool{toolutil.ValuePath("slug", "github"): true}, false); !reflect.DeepEqual(pruned, schema) {
			t.Errorf("pruned = %v, want it as it was", pruned)
		}
	})
}

// TestPruneOverrideValues_LeavesOutWhatTheInstanceLacks verifies that what an
// override writes over a property is pruned as the property is, in the object
// it is and in the entries of the list it is, and that the very map comes back
// when nothing of it is left out.
func TestPruneOverrideValues_LeavesOutWhatTheInstanceLacks(t *testing.T) {
	enum := map[string]any{"enum": []any{"title", "weight"}}
	members := map[string]any{"properties": map[string]any{"kept": map[string]any{}, "secret": map[string]any{}}}
	for _, tc := range []struct {
		name     string
		override toolutil.InputSchemaOverride
		pruned   string
		want     map[string]any
	}{
		{"a value of a list", toolutil.SchemaItemsOverride("fields", enum), toolutil.ListValuePath("fields", "weight"), map[string]any{"enum": []any{"title"}}},
		{"a member of an object", toolutil.InputSchemaOverride{PropertyPath: "filters", Values: members}, "filters.secret", map[string]any{"properties": map[string]any{"kept": map[string]any{}}}},
		{"another param", toolutil.SchemaItemsOverride("fields", enum), toolutil.ListValuePath("others", "weight"), enum},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pruneOverrideValues(tc.override, map[string]string{tc.pruned: "premium"}); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("pruneOverrideValues() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPruneSchemaProperties_AListOfLists_LosesWhatItsEntriesName verifies that
// a path written through two lists reaches the entries of the inner one, and
// that the schema given is not written to.
func TestPruneSchemaProperties_AListOfLists_LosesWhatItsEntriesName(t *testing.T) {
	grid := func(entry map[string]any) map[string]any {
		return map[string]any{"properties": map[string]any{
			"rows": map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"properties": entry}}},
		}}
	}
	text := map[string]any{"type": "string"}
	schema := grid(map[string]any{"secret": text, "kept": text})

	pruned := pruneSchemaProperties(schema, map[string]bool{"rows[][].secret": true}, false)
	if want := grid(map[string]any{"kept": text}); !reflect.DeepEqual(pruned, want) {
		t.Errorf("pruned = %v, want %v", pruned, want)
	}
	if want := grid(map[string]any{"secret": text, "kept": text}); !reflect.DeepEqual(schema, want) {
		t.Errorf("schema = %v, want the shared schema left as it was", schema)
	}
}

// TestGuidanceWithoutValues_CutsTheChoicesTheInstanceLacks verifies that the
// guidance of a param loses the choices written for the values left out, that
// nothing else of it and no other param's changes, that the guidance given is
// not written to, and that the very map comes back when no value of a guided
// param is left out.
func TestGuidanceWithoutValues_CutsTheChoicesTheInstanceLacks(t *testing.T) {
	const levels = "One of 5=Minimal access, 10=Guest, 15=Planner"
	guidance := map[string]toolutil.ParameterGuidance{
		"level": {ValueSource: levels, SemanticRole: "role"}, "other": {ValueSource: levels},
	}
	got := guidanceWithoutValues(guidance, map[string]string{"level=5": "premium", "level=10": "premium", "unguided=5": "premium", "other": "premium"})
	want := map[string]toolutil.ParameterGuidance{
		"level": {ValueSource: "One of 15=Planner", SemanticRole: "role"}, "other": {ValueSource: levels},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("guidanceWithoutValues() = %+v, want %+v", got, want)
	}
	if guidance["level"].ValueSource != levels {
		t.Errorf("the guidance given now reads %q, want it left as it was", guidance["level"].ValueSource)
	}
	same := guidanceWithoutValues(guidance, map[string]string{"unguided=5": "premium", "level": "premium"})
	if reflect.ValueOf(same).Pointer() != reflect.ValueOf(guidance).Pointer() {
		t.Error("guidanceWithoutValues() copied the guidance with nothing to cut")
	}
}

// sharedPrunedInput is the input two actions take, whose schema they share for
// being of one type.
type sharedPrunedInput struct {
	Name     string `json:"name"`
	Mirror   bool   `json:"mirror,omitempty"`
	Template string `json:"template,omitempty"`
}

// TestPruneSpecFieldsByTier_TwoActionsOfOneInputType_EachLosesItsOwnMembers
// verifies that two actions which take one input type, and so share its schema
// for the life of the process, are each served that schema without the members
// their own route declares, whichever is pruned first: what is derived for one
// is not handed to the other for being of the same type at the same tier.
func TestPruneSpecFieldsByTier_TwoActionsOfOneInputType_EachLosesItsOwnMembers(t *testing.T) {
	route := func(needs map[string]string) toolutil.ActionRoute {
		return toolutil.RouteAction(nil, func(context.Context, *gitlabclient.Client, sharedPrunedInput) (toolutil.DeleteOutput, error) {
			return toolutil.DeleteOutput{}, nil
		}).WithMemberNeeds(needs)
	}
	// sequential: the second pruning is the one that meets the first one's.
	for _, tc := range []struct {
		name  string
		needs map[string]string
		want  []string
	}{
		{name: "mirror", needs: map[string]string{"mirror": "premium"}, want: []string{"name", "template"}},
		{name: "template", needs: map[string]string{"template": "premium"}, want: []string{"mirror", "name"}},
		{name: "both", needs: map[string]string{"mirror": "premium", "template": toolutil.NeedsEnterpriseBuild}, want: []string{"name"}},
		{name: "none", want: []string{"mirror", "name", "template"}},
	} {
		spec := toolutil.NewActionSpec(tc.name, route(tc.needs), toolutil.ActionSpecOptions{})
		if !toolutil.SchemaShared(spec.Route.InputSchema) {
			t.Fatalf("%s: the input schema is not shared, so nothing derived from it is kept", tc.name)
		}
		pruned := pruneSpecFieldsByTier(spec, edition.Free, edition.BuildCommunity)
		if got := slices.Sorted(maps.Keys(asMap(pruned.Route.InputSchema["properties"]))); !slices.Equal(got, tc.want) {
			t.Errorf("%s: the action is served %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestPruneSchemaFieldsByTier_OneSchemaOfAnInputAndAnOutput_StaysStrictForTheInput
// verifies that a shared schema pruned of the same fields leniently, for an
// output, is not what the strict pruning of an input is answered with: it would
// let a caller send what the instance does not serve.
func TestPruneSchemaFieldsByTier_OneSchemaOfAnInputAndAnOutput_StaysStrictForTheInput(t *testing.T) {
	schema := toolutil.RouteAction(nil, func(context.Context, *gitlabclient.Client, sharedPrunedInput) (toolutil.DeleteOutput, error) {
		return toolutil.DeleteOutput{}, nil
	}).InputSchema
	above := map[string]string{"name": "premium"}

	lenient := pruneSchemaFieldsByTier(schema, above, true)
	strict := pruneSchemaFieldsByTier(schema, above, false)
	if lenient["additionalProperties"] != true {
		t.Errorf("the lenient form takes additional properties = %v, want true", lenient["additionalProperties"])
	}
	if strict["additionalProperties"] == true {
		t.Error("the strict form takes additional properties, as the lenient one does")
	}
}

// TestMergeActionSpecGroupOverrides_HandlesBlankOverrideMetadata verifies MergeActionSpecGroupOverrides handles blank override metadata.
func TestMergeActionSpecGroupOverrides_HandlesBlankOverrideMetadata(t *testing.T) {
	base := []ActionSpecGroup{{ToolName: "gitlab_project", Actions: []toolutil.ActionSpec{
		toolutil.NewActionSpec("get", testCatalogActionRoute("project_id"), toolutil.ActionSpecOptions{}),
		toolutil.NewActionSpec("list", testCatalogActionRoute("search"), toolutil.ActionSpecOptions{}),
	}}}
	overrides := []ActionSpecGroup{
		{ToolName: "", Actions: []toolutil.ActionSpec{toolutil.NewActionSpec("ignored", testCatalogActionRoute(), toolutil.ActionSpecOptions{})}},
		{ToolName: "gitlab_project", Actions: []toolutil.ActionSpec{{Name: ""}, toolutil.NewActionSpec("get", testCatalogActionRoute("id"), toolutil.ActionSpecOptions{})}},
	}

	merged := mergeActionSpecGroupOverrides(base, overrides)
	if len(merged) != 2 {
		t.Fatalf("merged groups = %+v, want invalid override plus consolidated group", merged)
	}
	if len(merged[1].Actions) != 3 || merged[1].Actions[0].Name != "list" || merged[1].Actions[2].Name != "get" {
		t.Fatalf("merged specs = %+v, want list, invalid override, then get", merged[1].Actions)
	}
}

// TestMergeActionSpecGroupOverrides_MoreOverridesThanBaseGroups_AddsEachInToolOrder
// verifies overrides naming groups the collection does not have are added as
// groups of their own, in tool-name order rather than the order they arrived
// in, even when they outnumber the base.
//
// Every other test hands this function one override, so the order of several
// new groups was never observed; it is the catalog's order, which every
// surface lists in.
func TestMergeActionSpecGroupOverrides_MoreOverridesThanBaseGroups_AddsEachInToolOrder(t *testing.T) {
	spec := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{})
	overrides := []ActionSpecGroup{
		{ToolName: "gitlab_zeta_probe", Actions: []toolutil.ActionSpec{spec}},
		{ToolName: "gitlab_alpha_probe", Actions: []toolutil.ActionSpec{spec}},
	}

	merged := mergeActionSpecGroupOverrides(nil, overrides)

	names := make([]string, 0, len(merged))
	for _, group := range merged {
		names = append(names, group.ToolName)
	}
	if want := []string{"gitlab_alpha_probe", "gitlab_zeta_probe"}; !slices.Equal(names, want) {
		t.Fatalf("merged groups = %q, want %q", names, want)
	}
}

// TestMergeActionSpecGroupOverrides_PreservesInvalidBaseGroup verifies base
// groups without a tool name are carried through for downstream validation.
func TestMergeActionSpecGroupOverrides_PreservesInvalidBaseGroup(t *testing.T) {
	base := []ActionSpecGroup{{ToolName: " "}}
	overrides := []ActionSpecGroup{{ToolName: "gitlab_project", Actions: []toolutil.ActionSpec{
		toolutil.NewActionSpec("list", testCatalogActionRoute(), toolutil.ActionSpecOptions{}),
	}}}

	merged := mergeActionSpecGroupOverrides(base, overrides)
	if len(merged) != 2 {
		t.Fatalf("merged groups = %+v, want invalid base plus override", merged)
	}
	if strings.TrimSpace(merged[0].ToolName) != "" {
		t.Fatalf("first merged group = %+v, want invalid base first", merged[0])
	}
}

// TestMergeActionSpecGroup_MetadataOverrides verifies explicit groups can
// override all group-level metadata while preserving base actions not replaced.
func TestMergeActionSpecGroup_MetadataOverrides(t *testing.T) {
	base := ActionSpecGroup{
		ToolName:     "gitlab_project",
		Title:        "Base title",
		Description:  "Base description",
		Actions:      []toolutil.ActionSpec{toolutil.NewActionSpec("list", testCatalogActionRoute(), toolutil.ActionSpecOptions{})},
		OwnerPackage: "baseowner",
	}
	formatter := func(any) *mcp.CallToolResult { return &mcp.CallToolResult{} }
	override := ActionSpecGroup{
		ToolName:               " gitlab_project ",
		Title:                  "Override title",
		Description:            "Override description",
		Icons:                  []mcp.Icon{{Source: "data:image/svg+xml;base64,test", MIMEType: "image/svg+xml", Sizes: []string{"any"}}},
		ReadOnly:               true,
		BaseDomain:             "project_override",
		EnterpriseOnly:         true,
		GitLabDotComOnly:       true,
		CapabilityRequirements: []string{"roots"},
		FormatResult:           formatter,
		OwnerPackage:           "overrideowner",
		SurfaceKind:            actioncatalog.SurfaceKindRuntimeUtility,
		Actions:                []toolutil.ActionSpec{toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{})},
	}

	merged := mergeActionSpecGroup(base, override)
	if merged.ToolName != "gitlab_project" || merged.Title != "Override title" || merged.Description != "Override description" {
		t.Fatalf("merged basic metadata = %+v", merged)
	}
	if len(merged.Icons) != 1 || merged.Icons[0].Source == "" {
		t.Fatalf("merged icons = %+v, want override icon", merged.Icons)
	}
	if !merged.ReadOnly || merged.BaseDomain != "project_override" || !merged.EnterpriseOnly || !merged.GitLabDotComOnly {
		t.Fatalf("merged flags = %+v, want override flags", merged)
	}
	if !slices.Equal(merged.CapabilityRequirements, []string{"roots"}) {
		t.Fatalf("capability requirements = %+v, want roots", merged.CapabilityRequirements)
	}
	if merged.FormatResult == nil || merged.FormatResult(nil) == nil {
		t.Fatal("merged formatter was not preserved")
	}
	if merged.OwnerPackage != "overrideowner" || merged.SurfaceKind != actioncatalog.SurfaceKindRuntimeUtility {
		t.Fatalf("merged owner/surface = %q/%q", merged.OwnerPackage, merged.SurfaceKind)
	}
	if len(merged.Actions) != 2 || merged.Actions[0].Name != "list" || merged.Actions[1].Name != "get" {
		t.Fatalf("merged actions = %+v, want base list plus override get", merged.Actions)
	}
}

// TestMergeActionSpecGroup_EmptyOverrideKeepsBaseMetadata pins the direction
// the merge is named for: an override contributes the fields it declares and
// leaves the rest of the base group alone.
//
// [TestMergeActionSpecGroup_MetadataOverrides] declares every field, so a merge
// that copied unconditionally would pass it while erasing the metadata an
// override deliberately says nothing about. Icons and capability requirements
// are where that is worst: a group would lose the domain icon every surface
// shows for it, and a group that requires an MCP capability would stop asking
// for it, both without a word anywhere.
func TestMergeActionSpecGroup_EmptyOverrideKeepsBaseMetadata(t *testing.T) {
	base := ActionSpecGroup{
		ToolName:               "gitlab_project",
		Title:                  "Base title",
		Description:            "Base description",
		Icons:                  []mcp.Icon{{Source: "data:image/svg+xml;base64,base", MIMEType: "image/svg+xml", Sizes: []string{"any"}}},
		CapabilityRequirements: []string{"roots"},
		BaseDomain:             "project",
		OwnerPackage:           "baseowner",
		Actions:                []toolutil.ActionSpec{toolutil.NewActionSpec("list", testCatalogActionRoute(), toolutil.ActionSpecOptions{})},
	}
	override := ActionSpecGroup{
		ToolName: "gitlab_project",
		Actions:  []toolutil.ActionSpec{toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{})},
	}

	merged := mergeActionSpecGroup(base, override)

	if len(merged.Icons) != 1 || merged.Icons[0].Source != "data:image/svg+xml;base64,base" {
		t.Errorf("merged icons = %+v, want the base icons an override declaring none must not take away", merged.Icons)
	}
	if !slices.Equal(merged.CapabilityRequirements, []string{"roots"}) {
		t.Errorf("merged capability requirements = %+v, want the base requirement kept", merged.CapabilityRequirements)
	}
	if merged.Title != "Base title" || merged.Description != "Base description" || merged.BaseDomain != "project" || merged.OwnerPackage != "baseowner" {
		t.Errorf("merged metadata = %+v, want every field the override left blank to come from the base", merged)
	}
	if len(merged.Actions) != 2 {
		t.Errorf("merged actions = %+v, want the base action plus the override's", merged.Actions)
	}
}

// TestBuildActionCatalog_InvalidExplicitGroupReturnsContext verifies invalid
// explicit groups fail with catalog-group context instead of surfacing raw validation errors.
func TestBuildActionCatalog_InvalidExplicitGroupReturnsContext(t *testing.T) {
	_, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{{ToolName: "gitlab_invalid"}}})
	if err == nil {
		t.Fatal("BuildActionCatalog() error = nil, want invalid group error")
	}
	if !strings.Contains(err.Error(), `build catalog group "gitlab_invalid"`) {
		t.Fatalf("BuildActionCatalog() error = %v, want group context", err)
	}
}

// TestBuildActionCatalog_CrossGroupDuplicateActionIDReturnsAddGroupContext
// verifies that when two distinct explicit spec groups (different
// ToolNames, so mergeActionSpecGroupOverrides never folds them together)
// resolve to the same canonical action ID, the second catalog.AddGroup
// call inside BuildActionCatalog's specGroups loop fails and the error is
// wrapped with "add catalog group %q" context naming the group that lost
// the race — distinct from the "build catalog group" context (a
// groupFromActionSpecGroup failure, covered by
// TestBuildActionCatalog_ActionSpecMapErrorReturnsContext) and the
// "add MCP action group" context (covered by
// TestBuildActionCatalog_DuplicateMCPGroupReturnsContext). Both probe
// groups share BaseDomain "zzz_probe_shared", so both project their "get"
// action to the identical ID "zzz_probe_shared.get" regardless of their
// own distinct ToolNames.
func TestBuildActionCatalog_CrossGroupDuplicateActionIDReturnsAddGroupContext(t *testing.T) {
	spec := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{ReadOnly: true, Idempotent: true})

	_, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{
		{ToolName: "gitlab_zzz_probe_a", BaseDomain: "zzz_probe_shared", Actions: []toolutil.ActionSpec{spec}},
		{ToolName: "gitlab_zzz_probe_b", BaseDomain: "zzz_probe_shared", Actions: []toolutil.ActionSpec{spec}},
	}})
	if err == nil {
		t.Fatal("BuildActionCatalog() error = nil, want cross-group duplicate action id error")
	}
	// mergeActionSpecGroupOverrides sorts merged groups by ToolName before
	// BuildActionCatalog's loop runs them through AddGroup in order, so
	// "gitlab_zzz_probe_a" is added first and "gitlab_zzz_probe_b" is the
	// one that collides.
	if !strings.Contains(err.Error(), `add catalog group "gitlab_zzz_probe_b"`) {
		t.Fatalf("BuildActionCatalog() error = %v, want add catalog group context for the colliding group", err)
	}
	if !strings.Contains(err.Error(), "duplicate action id") {
		t.Fatalf("BuildActionCatalog() error = %v, want it to mention duplicate action id", err)
	}
}

// TestBuildActionCatalog_CrossGroupAliasCollisionReturnsValidateContext
// verifies that BuildActionCatalog's final catalog.Validate() call (after
// every explicit spec group is individually added via AddGroup without
// conflict) still catches a cross-group alias collision and wraps it with
// "validate action catalog" context. AddGroup only checks action-ID and
// group-name uniqueness per group; it does not check aliases across
// groups, so two actions with different IDs (different BaseDomain, so no
// AddGroup conflict) that happen to share a plain Aliases entry pass
// AddGroup for both groups and are only rejected by the aggregate
// seenAliases check inside Catalog.Validate().
func TestBuildActionCatalog_CrossGroupAliasCollisionReturnsValidateContext(t *testing.T) {
	specA := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{
		ReadOnly: true, Idempotent: true, Aliases: []string{"zzz_shared_alias_probe"},
	})
	specB := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{
		ReadOnly: true, Idempotent: true, Aliases: []string{"zzz_shared_alias_probe"},
	})

	_, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{
		{ToolName: "gitlab_zzz_alias_probe_a", BaseDomain: "zzz_alias_probe_a", Actions: []toolutil.ActionSpec{specA}},
		{ToolName: "gitlab_zzz_alias_probe_b", BaseDomain: "zzz_alias_probe_b", Actions: []toolutil.ActionSpec{specB}},
	}})
	if err == nil {
		t.Fatal("BuildActionCatalog() error = nil, want cross-group alias collision error")
	}
	if !strings.Contains(err.Error(), "validate action catalog") {
		t.Fatalf("BuildActionCatalog() error = %v, want validate action catalog context", err)
	}
	if !strings.Contains(err.Error(), `alias "zzz_shared_alias_probe" maps to both`) {
		t.Fatalf("BuildActionCatalog() error = %v, want it to name the colliding alias", err)
	}
}

// TestGroupFromActionSpecGroup_DefaultsSurfaceKindToMetaGroup verifies the
// end-to-end contract that an explicit spec group left with a zero-value
// SurfaceKind ends up as actioncatalog.SurfaceKindMetaGroup in the built
// catalog, the same default NewGroup applies to ordinary domain-collected
// groups.
//
// The default is applied one layer down, in actioncatalog.CloneCatalogGroupSpec,
// which groupFromActionSpecGroup's first statement calls; the second check that
// used to sit beside it there could never fire and has been removed rather than
// left as a guard that guards nothing. What this test pins is the observable
// contract, which is where it belongs: a spec group that names no surface kind
// reaches the built catalog as a meta group.
func TestGroupFromActionSpecGroup_DefaultsSurfaceKindToMetaGroup(t *testing.T) {
	spec := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{ReadOnly: true, Idempotent: true})

	catalog, err := BuildActionCatalog(nil, ActionCatalogOptions{SpecGroups: []ActionSpecGroup{
		{ToolName: "gitlab_zzz_surfacekind_probe", BaseDomain: "zzz_surfacekind_probe", Actions: []toolutil.ActionSpec{spec}},
	}})
	if err != nil {
		t.Fatalf("BuildActionCatalog() error = %v", err)
	}
	group, ok := catalog.Group("gitlab_zzz_surfacekind_probe")
	if !ok {
		t.Fatal("catalog missing gitlab_zzz_surfacekind_probe group")
	}
	if group.SurfaceKind != actioncatalog.SurfaceKindMetaGroup {
		t.Fatalf("SurfaceKind = %q, want default %q", group.SurfaceKind, actioncatalog.SurfaceKindMetaGroup)
	}
}

// TestGroupFromActionSpecGroup_FillsMissingMetadataAndKeepsDeclared covers the
// defaults materialization applies to a group's presentation, from both sides:
// what a group that declares nothing is given, and what a group that declares
// something keeps. The icons and the formatter are two of them; the read-only
// mark derived from the actions and the description are the other two.
//
// Both sides are asserted because each default is one `if` away from the
// opposite behavior, and each direction is silent in its own way. A group left
// without icons registers with none, so the surface shows a domain with no
// mark; a group whose declared formatter is dropped renders its results through
// the shared dispatcher instead, which produces output rather than an error.
func TestGroupFromActionSpecGroup_FillsMissingMetadataAndKeepsDeclared(t *testing.T) {
	spec := toolutil.NewActionSpec("get", testCatalogActionRoute(), toolutil.ActionSpecOptions{ReadOnly: true, Idempotent: true})

	t.Run("a group with a mapped tool name gets its domain icon", func(t *testing.T) {
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_issue", Actions: []toolutil.ActionSpec{spec}})
		assertSameIcons(t, group.Icons, toolutil.IconIssue)
	})

	t.Run("a group no mapping names gets the server icon", func(t *testing.T) {
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_zzz_metadata_probe", Actions: []toolutil.ActionSpec{spec}})
		assertSameIcons(t, group.Icons, toolutil.IconServer)
	})

	t.Run("declared icons are kept", func(t *testing.T) {
		declared := []mcp.Icon{{Source: "data:image/svg+xml;base64,declared", MIMEType: "image/svg+xml", Sizes: []string{"any"}}}
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_issue", Icons: declared, Actions: []toolutil.ActionSpec{spec}})
		assertSameIcons(t, group.Icons, declared)
	})

	t.Run("a declared formatter is kept", func(t *testing.T) {
		sentinel := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "declared formatter"}}}
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{
			ToolName:     "gitlab_zzz_metadata_probe",
			Actions:      []toolutil.ActionSpec{spec},
			FormatResult: func(any) *mcp.CallToolResult { return sentinel },
		})
		if group.FormatResult == nil {
			t.Fatal("the declared formatter was dropped, so the group would render through the shared dispatcher instead")
		}
		if group.FormatResult(nil) != sentinel {
			t.Error("the group formats with some other function than the one it declared")
		}
	})

	// ReadOnly is the third default, and the one a client acts on: the meta
	// surface registers a marked group through AddReadOnlyMetaTool and every
	// other group as a tool that may write, so a group of reads that was never
	// derived read-only is announced as one that writes.
	t.Run("a group of reads that declares nothing is read-only", func(t *testing.T) {
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_zzz_metadata_probe", Actions: []toolutil.ActionSpec{spec}})
		if !group.ReadOnly {
			t.Error("ReadOnly = false, want it derived from actions that are all reads")
		}
	})

	t.Run("a group carrying a write is not read-only", func(t *testing.T) {
		write := toolutil.NewActionSpec("create", testCatalogActionRoute(), toolutil.ActionSpecOptions{})
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_zzz_metadata_probe", Actions: []toolutil.ActionSpec{spec, write}})
		if group.ReadOnly {
			t.Error("ReadOnly = true, want false for a group with a write among its actions")
		}
	})

	// The description is the fourth, and what a model reads to choose the
	// group: a declared one written over by the curated text would lose what
	// the domain says about itself, and an undeclared one left empty would
	// register a group that says nothing.
	t.Run("a group that declares no description gets the one its name maps to", func(t *testing.T) {
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_zzz_metadata_probe", Actions: []toolutil.ActionSpec{spec}})
		if want := "GitLab zzz metadata probe actions."; group.Description != want {
			t.Errorf("Description = %q, want %q", group.Description, want)
		}
	})

	t.Run("a declared description is kept", func(t *testing.T) {
		const declared = "Declared probe description."
		group := mustGroupFromActionSpecGroup(t, ActionSpecGroup{ToolName: "gitlab_zzz_metadata_probe", Description: declared, Actions: []toolutil.ActionSpec{spec}})
		if group.Description != declared {
			t.Errorf("Description = %q, want the declared %q", group.Description, declared)
		}
	})
}

// mustGroupFromActionSpecGroup materializes one spec group or fails the test.
func mustGroupFromActionSpecGroup(t *testing.T, specGroup ActionSpecGroup) actioncatalog.Group {
	t.Helper()
	group, err := groupFromActionSpecGroup(specGroup)
	if err != nil {
		t.Fatalf("groupFromActionSpecGroup(%s) error = %v", specGroup.ToolName, err)
	}
	return group
}

// assertSameIcons compares two icon sets by source, which identifies an icon
// without asserting the bytes of its artwork.
func assertSameIcons(t *testing.T, got, want []mcp.Icon) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("icons = %d entries, want %d", len(got), len(want))
	}
	for index := range want {
		if got[index].Source != want[index].Source {
			t.Errorf("icon %d source = %q, want %q", index, got[index].Source, want[index].Source)
		}
	}
}

// TestEnsureActionSpecOwners_FillsMissingOwnersDefensively verifies owner
// defaults are applied to clones without mutating caller-owned specs.
func TestEnsureActionSpecOwners_FillsMissingOwnersDefensively(t *testing.T) {
	specs := []toolutil.ActionSpec{
		toolutil.NewActionSpec("missing", testCatalogActionRoute(), toolutil.ActionSpecOptions{}),
		toolutil.NewActionSpec("existing", testCatalogActionRoute(), toolutil.ActionSpecOptions{OwnerPackage: "custom"}),
	}

	got := ensureActionSpecOwners(specs, "fallback")
	if len(got) != 2 {
		t.Fatalf("ensureActionSpecOwners() returned %d specs, want 2", len(got))
	}
	if got[0].OwnerPackage != "fallback" || got[1].OwnerPackage != "custom" {
		t.Fatalf("owners = %q/%q, want fallback/custom", got[0].OwnerPackage, got[1].OwnerPackage)
	}
	got[0].OwnerPackage = "mutated"
	if specs[0].OwnerPackage != "" {
		t.Fatalf("input spec owner mutated to %q", specs[0].OwnerPackage)
	}
	if ensureActionSpecOwners(nil, "fallback") != nil {
		t.Fatal("ensureActionSpecOwners(nil) returned non-nil")
	}
}

// testCatalogActionRoute supports test catalog action route assertions in
// tools tests. It carries a binder because a catalog requires one of every
// action: a route without one keeps the client its closure captured, which for
// a shared catalog is the credential-less one.
func testCatalogActionRoute(params ...string) toolutil.ActionRoute {
	properties := make(map[string]any, len(params))
	for _, param := range params {
		properties[param] = map[string]any{"type": "string"}
	}
	route := toolutil.ActionRoute{
		InputSchema: map[string]any{
			"type":       "object",
			"properties": properties,
		},
	}
	return route.WithBoundHandler(nil, func(*gitlabclient.Client) toolutil.ActionFunc {
		return func(context.Context, map[string]any) (any, error) {
			return map[string]any{}, nil
		}
	})
}

// mustBuildActionCatalog builds action catalog test fixtures and fails the test on error.
func mustBuildActionCatalog(t *testing.T, client *gitlabclient.Client, opts ActionCatalogOptions) *actioncatalog.Catalog {
	t.Helper()
	if client == nil && cacheableCatalogOptions(opts) {
		catalog, err := sharedActionCatalog(opts)
		if err != nil {
			t.Fatalf("BuildActionCatalog(%+v) error = %v", opts, err)
		}
		return catalog
	}
	catalog, err := BuildActionCatalog(client, opts)
	if err != nil {
		t.Fatalf("BuildActionCatalog(%+v) error = %v", opts, err)
	}
	return catalog
}

// newGitLabDotComClient constructs GitLab dot com client test fixtures.
func newGitLabDotComClient(t *testing.T) *gitlabclient.Client {
	t.Helper()
	client, err := gitlabclient.NewClient(&config.Config{
		GitLabURL:      "https://gitlab.com",
		GitLabToken:    "test-token",
		DisableRetries: true,
	})
	if err != nil {
		t.Fatalf("NewClient(gitlab.com) error = %v", err)
	}
	return client
}

// mustBuildWholeCatalog builds, at Ultimate and with the MCP group, the
// catalog of every action some instance class is served: the GitLab.com
// build with the self-managed-only actions folded into their groups. A test
// that holds the whole catalog to a rule reads this one, since neither class
// is served all of it once an action is self-managed-only (issue 2083). It is
// never served, and its handlers are not bound to a usable client: only the
// metadata is read.
func mustBuildWholeCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	dotcom := newGitLabDotComClient(t)
	selfManagedOnly := make([]ActionSpecGroup, 0)
	for _, group := range CollectActionSpecs(nil) {
		kept := make([]toolutil.ActionSpec, 0)
		for _, spec := range group.Actions {
			if spec.SelfManagedOnly {
				kept = append(kept, spec)
			}
		}
		if len(kept) > 0 {
			group = actioncatalog.CloneCatalogGroupSpec(group)
			group.Actions = kept
			selfManagedOnly = append(selfManagedOnly, group)
		}
	}
	groups := filterActionSpecGroupsByTier(mergeActionSpecGroupOverrides(CollectActionSpecs(dotcom), selfManagedOnly), edition.Ultimate, edition.BuildEnterprise)
	catalog := actioncatalog.NewCatalog()
	for _, specGroup := range groups {
		group, err := groupFromActionSpecGroup(specGroup)
		if err != nil {
			t.Fatalf("build catalog group %q: %v", specGroup.ToolName, err)
		}
		if err = catalog.AddGroup(group); err != nil {
			t.Fatalf("add catalog group %q: %v", group.ToolName, err)
		}
	}
	if err := catalog.AddGroup(BuildMCPActionGroup(dotcom)); err != nil {
		t.Fatalf("add MCP action group: %v", err)
	}
	return catalog
}

// selfManagedOrbitWrites are the Orbit actions GitLab serves an administrator
// of a self-managed or Dedicated instance and refuses on GitLab.com
// (ee/app/policies/ee/global_policy.rb at v19.6.1-ee, issue 2083).
var selfManagedOrbitWrites = []string{"orbit.exclude_group", "orbit.instance_start_trial", "orbit.unexclude_group"}

// TestBuildActionCatalog_OrbitActions_FollowTheInstanceClass holds the
// gitlab_orbit group to the instance class GitLab serves each Orbit action
// on, at each tier: a self-managed Premium or Ultimate catalog holds the three
// administrator writes and nothing else of Orbit, a GitLab.com one holds every
// other Orbit action and none of the three, and a Free catalog holds none.
func TestBuildActionCatalog_OrbitActions_FollowTheInstanceClass(t *testing.T) {
	tests := []struct {
		name   string
		client *gitlabclient.Client
		tier   edition.Tier
		want   func(ids []string) bool
	}{
		{name: "self-managed free", tier: edition.Free, want: func(ids []string) bool { return len(ids) == 0 }},
		{name: "self-managed premium", tier: edition.Premium, want: isSelfManagedOrbit},
		{name: "self-managed ultimate", tier: edition.Ultimate, want: isSelfManagedOrbit},
		{name: "gitlab.com free", client: newGitLabDotComClient(t), tier: edition.Free, want: func(ids []string) bool { return len(ids) == 0 }},
		{name: "gitlab.com premium", client: newGitLabDotComClient(t), tier: edition.Premium, want: isGitLabComOrbit},
		{name: "gitlab.com ultimate", client: newGitLabDotComClient(t), tier: edition.Ultimate, want: isGitLabComOrbit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, tt.client, ActionCatalogOptions{Tier: tt.tier, Build: edition.BuildEnterprise})
			var ids []string
			if group, ok := catalog.Group("gitlab_orbit"); ok {
				for _, action := range group.ActionsInOrder() {
					ids = append(ids, string(action.ID))
				}
			}
			slices.Sort(ids)
			if !tt.want(ids) {
				t.Errorf("gitlab_orbit actions = %v", ids)
			}
		})
	}
}

// isSelfManagedOrbit reports whether ids are exactly the self-managed Orbit
// writes.
func isSelfManagedOrbit(ids []string) bool {
	return slices.Equal(ids, selfManagedOrbitWrites)
}

// isGitLabComOrbit reports whether ids are GitLab.com's eighteen Orbit
// actions, none of them a self-managed write.
func isGitLabComOrbit(ids []string) bool {
	if len(ids) != 18 {
		return false
	}
	for _, id := range selfManagedOrbitWrites {
		if slices.Contains(ids, id) {
			return false
		}
	}
	return true
}

// TestServedOnInstanceClass_ReadsTheTwoFlags holds the rule the catalog and
// the gitlab_orbit builder share to each combination of the two instance
// class flags.
func TestServedOnInstanceClass_ReadsTheTwoFlags(t *testing.T) {
	tests := []struct {
		name                     string
		spec                     toolutil.ActionSpec
		wantSelfManaged, wantCom bool
	}{
		{name: "every class", spec: toolutil.ActionSpec{}, wantSelfManaged: true, wantCom: true},
		{name: "GitLab.com only", spec: toolutil.ActionSpec{GitLabDotComOnly: true}, wantCom: true},
		{name: "self-managed only", spec: toolutil.ActionSpec{SelfManagedOnly: true}, wantSelfManaged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := servedOnInstanceClass(tt.spec, false); got != tt.wantSelfManaged {
				t.Errorf("self-managed = %t, want %t", got, tt.wantSelfManaged)
			}
			if got := servedOnInstanceClass(tt.spec, true); got != tt.wantCom {
				t.Errorf("GitLab.com = %t, want %t", got, tt.wantCom)
			}
		})
	}
}

// TestForInstanceClass_KeepsWhatTheClassIsServed holds the filter to each group
// a class can meet: one served whole passes as it came, one served in part
// keeps the rest in order, and one with nothing left is dropped rather than
// registered as a tool with no action. The groups it was handed are the
// caller's, and are left as they were.
func TestForInstanceClass_KeepsWhatTheClassIsServed(t *testing.T) {
	groups := []ActionSpecGroup{
		{ToolName: "gitlab_everywhere", Actions: []toolutil.ActionSpec{{Name: "get"}}},
		{ToolName: "gitlab_mixed", Actions: []toolutil.ActionSpec{{Name: "list"}, {Name: "dotcom", GitLabDotComOnly: true}, {Name: "self_managed", SelfManagedOnly: true}, {Name: "delete"}}},
		{ToolName: "gitlab_dotcom", Actions: []toolutil.ActionSpec{{Name: "query", GitLabDotComOnly: true}}},
		{ToolName: "gitlab_self_managed", Actions: []toolutil.ActionSpec{{Name: "index", SelfManagedOnly: true}}},
	}
	names := func(served []ActionSpecGroup) []string {
		var out []string
		for _, group := range served {
			line := []string{group.ToolName + ":"}
			for _, action := range group.Actions {
				line = append(line, action.Name)
			}
			out = append(out, strings.Join(line, " "))
		}
		return out
	}
	before := names(groups)
	for _, tt := range []struct {
		name   string
		dotcom bool
		want   []string
	}{
		{name: "self-managed", want: []string{"gitlab_everywhere: get", "gitlab_mixed: list self_managed delete", "gitlab_self_managed: index"}},
		{name: "GitLab.com", dotcom: true, want: []string{"gitlab_everywhere: get", "gitlab_mixed: list dotcom delete", "gitlab_dotcom: query"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := names(forInstanceClass(groups, tt.dotcom)); !slices.Equal(got, tt.want) {
				t.Errorf("forInstanceClass = %q, want %q", got, tt.want)
			}
			if after := names(groups); !slices.Equal(after, before) {
				t.Errorf("the groups handed in became %q, want them left as %q", after, before)
			}
		})
	}
}

// assertCatalogHasAction checks catalog has action invariants for tests.
func assertCatalogHasAction(t *testing.T, catalog *actioncatalog.Catalog, actionID actioncatalog.ActionID) {
	t.Helper()
	if _, ok := catalog.Action(actionID); !ok {
		t.Fatalf("catalog missing action %s", actionID)
	}
}

// assertCatalogMissingAction checks catalog missing action invariants for tests.
func assertCatalogMissingAction(t *testing.T, catalog *actioncatalog.Catalog, actionID actioncatalog.ActionID) {
	t.Helper()
	if _, ok := catalog.Action(actionID); ok {
		t.Fatalf("catalog contains action %s", actionID)
	}
}

const (
	// expectedFreeEnterpriseBuildCatalogActions is what the same tier serves on
	// an Enterprise Edition build: the base, the twenty-four actions
	// [enterpriseBuildActions] names and the twenty-eight
	// [registrationFeatureActions] does.
	expectedFreeEnterpriseBuildCatalogActions = expectedBaseDynamicCatalogActions + 24 + 28
	// expectedBaseDynamicCatalogActions identifies the expected base (Free tier
	// on Community Edition)
	// dynamic catalog actions. 1148 = 1155 −7 admin.license_*, which only an
	// Enterprise Edition build has. 1155 = 1156 −1
	// environment.deployment_approve_or_reject, which only the Enterprise
	// Edition mounts and a Premium license opens. 1156 = 1151 +
	// ci_catalog.bundled_component_list,
	// ci_catalog.bundled_component_get, ci_catalog.bundled_version_get,
	// admin.offline_export_cancel and admin.offline_import_list (Free, GitLab
	// 19.7). The 1151 = 1150 + issue.work_item_convert (Free). The
	// 1150 = 1149 + group.organization_user_get
	// (Free, GitLab 19.7). The 1149 = 1148 + pipeline.list_with_user (Free,
	// client-go v3.69.0). The 1148 = 1147 +
	// merge_request.rerequest_review (Free, client-go v3.62.0). The 1147
	// was 1128 + the nineteen Free actions of
	// R-ROUTE layer S7: admin.ssh_cert_list, ssh_cert_create, ssh_cert_delete,
	// token_identify, token_revoke, system_hook_set_custom_header,
	// system_hook_delete_custom_header, topic_merge,
	// usage_data_increment_counter, usage_data_increment_unique_users and the
	// four admin.offline_export_list, offline_export_get,
	// offline_export_create and offline_import_create (issue 1952), and
	// admin.license_list, license_get_by_id, license_usage_export,
	// license_refresh_billable_users and credit_card_validation_update
	// (issue 1950). The 1128 was 1104 + the twenty-four Free admin
	// actions of R-ROUTE layer S6: nine of a project's infrastructure (issue
	// 1954), admin.terraform_state_download,
	// admin.terraform_state_version_download, admin.terraform_state_write,
	// the four admin.terraform_state_protection_rule_* actions,
	// admin.secure_file_download and admin.error_tracking_create_settings;
	// and fifteen of database and background maintenance (issue 1948),
	// admin.db_migration_pending_list, the two admin.db_dictionary_table_*
	// reads, the four admin.batched_background_migration_* and four
	// admin.batched_background_operation_* actions,
	// admin.sidekiq_queue_delete and the three
	// admin.sidekiq_concurrency_limit_* actions. The 1104 was 1084 + the twenty Free actions of
	// R-ROUTE layer S5, the work item REST relations and children (issue
	// 1942): the project and namespace relation lists and child list and
	// reorder. The 1084 was 1056 + the twenty-eight Free actions of
	// R-ROUTE layer S4, the work item REST notes and discussions (issue
	// 1941): the ten issue.work_item_note_* and
	// issue.namespace_work_item_note_* actions and the eighteen
	// issue.work_item_discussion_* and issue.namespace_work_item_discussion_*
	// actions. The 1056 was 1036 + the twenty Free actions of
	// R-ROUTE layer S3 (issue 1605): the six group.organization_* actions
	// and admin.organization_restore and admin.organization_transfer_users;
	// group.group_upload_download_by_id, group.group_upload_download_by_secret,
	// group.group_relations_download, group.group_label_update_by_body and
	// group.group_label_delete_by_name; and the five group.application_*
	// actions and the two group.placeholder_reassignment_* actions. The 1036
	// was 1031 + the five Free actions of
	// R-ROUTE layer S2 (issue 1605): group.member_direct_list,
	// group.subgroup_direct_list, group.transfer_to_organization,
	// group.cert_cluster_discover and group.avatar_download. The 1031 was
	// 1010 + the twenty-one Free actions of R-ROUTE layer S1: package.group_terraform_module_download (issue
	// 1615); the eight project.relations_export_*, relation_import*,
	// import_from_url, import_from_s3 and import_git actions,
	// project.hook_event_list, hook_event_resend, share_location_list,
	// transfer_location_list, member_import, repository_size_recalculate
	// and member_direct_list, and project.jira_connect_subscribe,
	// pages_domain_verify, pages_access, upload_download and
	// upload_download_by_secret (issue 1606). The 1010 was 959 + the fifty-one Free actions of
	// the package domain in R-ROUTE wave 5 (issue 1615): package.pipeline_list,
	// package.file_download, the twelve package.debian_distribution_* and
	// package.group_debian_distribution_* actions, and the thirty-seven Free
	// actions of the packageformats package (the format downloads, the NuGet
	// feed reads and the two Conan pings). The 959 was 946 + the thirteen
	// Free actions of R-ROUTE wave 4: pipeline.list_mine and pipeline.schedule_get_variable
	// (issue 1604); merge_request.legacy_changes and merge_request.merge_ref
	// (issue 1608); mr_review.discussion_note_list,
	// mr_review.discussion_note_get, mr_review.suggestion_apply and
	// mr_review.suggestion_batch_apply (issue 1609); and issue.clone,
	// issue.user_agent_detail, issue.discussion_note_list,
	// issue.discussion_note_get and issue.discussion_resolve (issue 1940).
	// The 946 was 945 + project.clear_runner_cache (Free, client-go
	// v3.60.0). The 945 was 897 + the forty-eight Free
	// actions of R-ROUTE wave 3: the twelve of the repository domain (issue 1610),
	// repository.archive_download, repository.snapshot_download,
	// repository.changed_paths, repository.diff_stats,
	// repository.diverging_commits, repository.health,
	// repository.blob_batch, repository.commit_discussion_note_list,
	// repository.commit_discussion_note_get, repository.commit_sequence,
	// repository.file_blame_metadata and repository.web_commit_public_key;
	// branch.exists, branch.legacy_protect and branch.legacy_unprotect
	// (issue 1611); the twenty-six of the user domain (issue 1612),
	// user.revoke_gpg_key, user.revoke_gpg_key_for_user,
	// user.preferences_get, user.preferences_update, user.update_status,
	// user.counts, the four user.support_pin_* actions, user.follow,
	// user.unfollow, user.followers, user.following, the five
	// user.application_* actions, the two user.push_subscription_* actions
	// and the five user.vscode_settings_* actions; the five Free ones of
	// the access domain (issue 1613), access.invite_update_project,
	// access.invite_update_group, access.invite_delete_project,
	// access.invite_delete_group and access.token_personal_self_associations;
	// job.artifacts_tree (issue 1620); and runner.projects (issue 1621). The
	// 897 was 881 + the sixteen Free actions of R-ROUTE
	// wave 2: snippet.discussion_note_list, snippet.discussion_note_get,
	// snippet.project_file_content, snippet.user_agent_detail and
	// snippet.project_user_agent_detail (issue 1623), wiki.note_list,
	// wiki.note_get, wiki.note_create, wiki.note_update and wiki.note_delete
	// (issue 1622), release.asset_download (issue 1624),
	// environment.delete_review_apps (issue 1625), search.glql and
	// search.glql_schema (issue 1627), ci_catalog.publish (issue 1631) and
	// model_registry.mlflow_artifact_download (issue 1634). The 881 was 879 +
	// feature_flags.feature_flag_settings_get and
	// feature_flags.feature_flag_settings_update (Free, GitLab 19.4, issue
	// 1626). The 879 was 878 + environment.stop_stale (Free, client-go
	// v3.45.0). The 878 was 876 + group.group_upload and
	// group.shared_project_delete (Free, client-go v3.42.0). The 876 was 874 +
	// runner.reset_token_by_token and runner.router_discovery (Free,
	// client-go v3.18.0). The 874 was 872 +
	// project.milestone_promote and
	// pipeline.resource_group_current_job (Free, client-go v3.18.0 and
	// v3.19.0). The 872 was 870 + group.service_account_get and
	// project.service_account_get (Free, GitLab 19.4). The 870 was 869 +
	// package.get (Free, client-go v3.14.0), and the 869 was 870 −1 group
	// board delete gated to Premium
	// (group_boards.md states the tier on the delete as on the create, and
	// GitLab refuses both on a group that may not hold several boards). That
	// 870 was 858 + 12 achievement actions (Free, client-go v2.64.0), and the
	// 858 was 872 −11 group webhooks −3 MR dependencies gated to Premium
	// (group_webhooks.md and merge request dependencies are
	// Premium/Ultimate). See cmd/audit_edition_tier.
	expectedBaseDynamicCatalogActions = 1148
	// expectedEnterpriseDynamicCatalogActions identifies the expected enterprise dynamic catalog actions constant used by this package.
	// 1678 = 1686 −8 storage limit exclusions and experiments, which GitLab.com
	// alone serves. 1686 = 1673 + audit_event.kind_catalog_list (Premium) and the twelve
	// audit_event.stream_* actions over the event and namespace filters of a
	// streaming destination (Ultimate). The
	// 1673 = 1665 + the eight audit_event.stream_* actions that list, create,
	// update and delete the audit event streaming destinations of a group and
	// of the instance (Ultimate). The
	// 1665 = 1656 + the nine actions of the compliance violations, statuses
	// and coverage (Ultimate). The
	// 1656 = 1649 + the seven actions of the compliance requirements, their
	// controls and the library of controls (Ultimate). The
	// 1649 = 1640 + the compliance framework actions: the seven of a group's
	// and a project's frameworks (Premium) and the two of the templates
	// (Ultimate). The
	// 1640 = 1629 + security_finding.get, security_finding.state_confirm,
	// security_finding.state_dismiss, security_finding.state_resolve,
	// security_finding.state_revert,
	// security_finding.detected_severity_replace,
	// security_finding.issue_create, security_finding.merge_request_create,
	// security_finding.external_issue_create,
	// security_finding.secret_validity_check and
	// security_finding.remediation_schedule (Ultimate). The
	// 1629 = 1625 + vulnerability.group_list, vulnerability.instance_list,
	// vulnerability.group_severity_count and
	// vulnerability.instance_severity_count (Ultimate). The
	// 1625 = 1617 + the five Free actions of GitLab 19.7 the base count names,
	// admin.import_restore_github_updates and
	// project.dependency_firewall_evaluate_cache (Premium) and
	// compliance_policy.store_tool_call_snapshot (Ultimate). The
	// 1617 = 1616 + issue.work_item_convert (Free). The
	// 1616 = 1615 + group.organization_user_get (Free, GitLab 19.7). The
	// 1615 = 1614 + group.organization_artifact_central_get (Premium, GitLab
	// 19.7). The
	// 1614 = 1613 + pipeline.list_with_user (Free, client-go v3.69.0). The
	// 1613 = 1610 + orbit.instance_start_trial, orbit.exclude_group and
	// orbit.unexclude_group (Premium), the Orbit administrator writes GitLab
	// serves only on a self-managed or Dedicated instance
	// (ee/app/policies/ee/global_policy.rb) and the catalog offers there since
	// issue 2083 (SelfManagedOnly; the GitLab.com count loses them). The
	// 1610 = 1609 + merge_request.rerequest_review (Free, client-go
	// v3.62.0). The 1609 = 1617 - the eight group.credential_* actions of the group
	// credentials inventory, which GitLab.com alone serves
	// (ee/lib/api/manage/groups.rb) and the catalog withholds from a
	// self-managed instance since issue 2002 (GitLabDotComOnly; the GitLab.com
	// count keeps them). The 1617 = 1619 - project.google_cloud_integration_script and
	// project.google_cloud_runner_script, which GitLab.com alone serves and
	// the catalog withholds from a self-managed instance since the review of
	// R-ROUTE layer S1 (GitLabDotComOnly, Free on GitLab.com; the GitLab.com
	// count keeps them). The 1619 = 1599 + the twenty Premium admin actions of search and indexing
	// in R-ROUTE layer S8 (issue 1947), routes only GitLab's Enterprise
	// Edition codebase mounts: the seven admin.active_context_* actions of
	// ActiveContext's connections, collections, enabled namespaces and dead
	// queue, the six admin.zoekt_* actions of Zoekt's nodes, indexed
	// namespaces, replica override and project index,
	// admin.search_migration_list and search_migration_get,
	// admin.elasticsearch_namespace_rollout and
	// elasticsearch_namespace_rollback, and the three
	// admin.knowledge_graph_namespace_* actions. The 1599 was 1562 + the
	// thirty-seven actions of R-ROUTE layer S7: its
	// nineteen Free ones (see the base count) and the eighteen only GitLab's
	// Enterprise Edition codebase mounts, served from Premium:
	// admin.ai_catalog_seed_external_agents and the five admin.experiment_*
	// actions (issue 1952), and the twelve admin.namespace_subscription_*,
	// namespace_update, namespace_compute_minutes_*,
	// storage_limit_exclusion_* and namespace_add_on_purchase_* actions
	// (issue 1950). The 1562 was 1530 + the thirty-two admin actions of R-ROUTE layer S6: its
	// twenty-four Free ones (see the base count), the four Ultimate
	// admin.cluster_agent_url_config_* actions of an agent's URL
	// configurations (issue 1954), and the four Premium
	// admin.data_management_* actions of the Geo data management API (issue
	// 1948), list, get, checksum and checksum_all. The 1530 was 1499 + the thirty-one work item REST relation and child
	// actions of R-ROUTE layer S5 (issue 1942): the twenty Free ones of the
	// base count and the eleven paid group and feature flag lists. The 1499
	// was 1470 + the twenty-nine work item REST note and discussion
	// actions of R-ROUTE layer S4 (issue 1941): the twenty-eight Free ones of
	// the base count and issue.group_work_item_discussion_resolve (Premium).
	// The 1470 was 1429 + the forty-one actions of R-ROUTE layer S3 (issue 1605):
	// its twenty Free ones (see the base count), the fifteen paid ones of the
	// group's identity, credential, secrets and approval rule routes (the
	// three LDAP group actions, the four SAML identity actions, the four
	// resource token actions, group.secrets_manager_token_create and the
	// three group.approval_rule_* actions), and the six Premium actions of a
	// group wiki, group.wiki_note_list, _get, _create, _update and _delete
	// and group.wiki_upload_attachment. The 1429 was 1398 + the thirty-one
	// actions of R-ROUTE layer S2 (issue
	// 1605): the five Free ones the base count names and twenty-six paid
	// ones (the epic routes of the Epics REST API, a group hook's events,
	// the billable, pending and LDAP-overridden members). The 1398 was
	// 1367 + the thirty-one actions of R-ROUTE layer S1: its
	// twenty-one Free ones (see the base count); the four Premium
	// project.approval_setting_* actions, project.google_cloud_integration_script
	// and google_cloud_runner_script (Premium then), project.dependency_firewall_enablement
	// and project.secrets_manager_token_create (Premium) and
	// attestation.signing_certificate_list (Ultimate) of issue 1606; and
	// vulnerability.create_from_finding (Ultimate, issue 1617). The 1367 was
	// 1216 + the hundred and fifty-one actions of R-ROUTE wave 5:
	// the sixty-one Premium virtual_registry.* actions, the
	// gitlab_virtual_registry group the catalog did not hold (issue 1616):
	// the container, Maven and npm virtual registries, their upstreams, the
	// links that order them, their caches and cache entries, the connection
	// tests, the Maven download and the cleanup policy; the fifty-three
	// actions of the package domain (issue 1615), its fifty-one Free ones
	// (see the base count) and package.dependency_proxy_maven_download and
	// package.dependency_proxy_npm_download (Premium, routes only the EE
	// codebase mounts); the nineteen Ultimate actions of the vulnerability
	// domain (issue 1617): vulnerability.issue_link_list, issue_link_create,
	// issue_link_delete, ai_detection_update, note_list, note_get,
	// note_create, note_update, note_delete, export_project_create,
	// export_group_create, export_instance_create, export_get,
	// export_download, archive_export_create, archive_export_get,
	// archive_export_download, occurrence_list and sast_scan; and the
	// eighteen duo.* actions (Premium, issue 1619), the gitlab_duo group's:
	// the Duo Agent Platform's flows (workflow_create, workflow_restart,
	// workflow_resume, workflow_trace, workflow_tool_list,
	// workflow_agent_privilege_list and the three workflow_session_file_*
	// actions), chat_completion, git_command, code_completion,
	// code_suggestions_enabled and the five agent_* actions of an external
	// agent's sessions. The 1216 was 1178 + the thirty-eight actions of
	// R-ROUTE wave 4: its thirteen
	// Free ones (see the base count); merge_request.create_ci_config
	// (Premium, a route only the EE codebase mounts, issue 1604); six
	// Premium ones of the merge request domain (issue 1608),
	// merge_request.approval_rule_get,
	// merge_request.approval_settings_mr_get,
	// merge_request.legacy_approvals_required_set,
	// merge_request.blockees_list, merge_request.dependency_get and
	// merge_request.code_review_analytics; the thirteen
	// compliance_policy.store_* actions of the policy store (Ultimate, issue
	// 1618); and five Premium ones of the issue domain (issue 1940),
	// issue.event_issue_weight_get and the four issue.metric_image_* actions
	// of an incident. The 1178 was 1177 + project.clear_runner_cache (Free,
	// client-go v3.60.0). The 1177 was 1128 + the
	// forty-eight Free actions of R-ROUTE wave 3 (see the
	// base count) + access.token_exchange (Premium, issue 1613). The 1128
	// was 1105 + the sixteen Free actions of R-ROUTE wave 2 (see the base
	// count) + its seven paid ones: release.evidence_create (Premium, issue
	// 1624), search.semantic_code (Premium, issue 1627), geo.proxy_graphql
	// (Premium, issue 1628), member_role.list_admin,
	// member_role.create_admin and member_role.delete_admin (Ultimate, issue
	// 1629) and enterprise_user.update (Premium, issue 1633). The 1105
	// was 1103 + dependency.project_export_create and
	// dependency.group_export_create (Ultimate, issue 1632). The 1103 was
	// 1102 + dora_metrics.deployment_frequency (Ultimate, issue 1630).
	// The 1102 was 1100 + feature_flags.feature_flag_settings_get and
	// feature_flags.feature_flag_settings_update (Free, GitLab 19.4, issue
	// 1626). The 1100 was 1099 + environment.stop_stale (Free, client-go
	// v3.45.0). The 1099 was 1097 + group.group_upload and group.shared_project_delete (Free,
	// client-go v3.42.0). The 1097 was 1095 + runner.reset_token_by_token and
	// runner.router_discovery (Free, client-go v3.18.0). The 1095 was 1092 +
	// project.milestone_promote,
	// pipeline.resource_group_current_job (Free) and
	// project.milestone_burndown (Premium), client-go v3.18.0 and v3.19.0.
	// The 1092 was 1090 + group.service_account_get and project.service_account_get
	// (Free, GitLab 19.4). The 1090 was 1089 + package.get (Free, client-go
	// v3.14.0), and the 1089 was 1077
	// + 12 achievement actions (Free, client-go v2.64.0), and the 1077 was
	// 1069 + 7 work item saved view actions (get/list/create/update/
	// delete/subscribe/unsubscribe, Free, client-go v2.62.0)
	// + 1 Dependency Firewall package evaluation (Premium).
	expectedEnterpriseDynamicCatalogActions = 1678
	// expectedGitLabComEnterpriseCatalogActions identifies the expected GitLab com enterprise catalog actions constant used by this package.
	// 1705 = 1712 −7 admin.license_*, which self-managed instances alone serve.
	// 1712 = 1699 + the thirteen audit event actions the enterprise count
	// names. The
	// 1699 = 1691 + the eight audit event streaming actions the enterprise
	// count names. The
	// 1691 = 1682 + the nine actions of the compliance reports the enterprise
	// count names. The
	// 1682 = 1675 + the seven actions of the compliance requirements the
	// enterprise count names. The
	// 1675 = 1666 + the compliance actions the enterprise count names. The
	// 1666 = 1655 + the eleven security finding actions the enterprise count names.
	// The 1655 = 1651 + the four vulnerability actions the enterprise count names.
	// The 1651 = 1642 + the eight the enterprise count names and
	// user.delete_phone_number (GitLabDotComOnly, GitLab 19.7). The
	// 1642 = 1641 + issue.work_item_convert (Free). The
	// 1641 = 1640 + group.organization_user_get (Free, GitLab 19.7). The
	// 1640 = 1639 + group.organization_artifact_central_get (Premium, GitLab
	// 19.7). The
	// 1639 = 1638 + pipeline.list_with_user (Free, client-go v3.69.0). The
	// 1638 = 1641 - orbit.instance_start_trial, orbit.exclude_group and
	// orbit.unexclude_group, which GitLab refuses on GitLab.com and the catalog
	// serves only to a self-managed instance since issue 2083 (see the
	// self-managed enterprise count). The 1641 = 1640 +
	// merge_request.rerequest_review (Free, client-go
	// v3.62.0). The 1640 = 1620 + the twenty admin actions of search and indexing in
	// R-ROUTE layer S8 (see the self-managed enterprise count). The 1620 was
	// 1583 + the thirty-seven actions of R-ROUTE layer S7 (see the
	// self-managed enterprise count). The 1583 was 1551 + the thirty-two
	// admin actions of R-ROUTE layer S6 (see the
	// self-managed enterprise count). The 1551 was 1520 + the thirty-one
	// actions of R-ROUTE layer S5 (see the
	// self-managed enterprise count). The 1520 was 1491 + the twenty-nine
	// actions of R-ROUTE layer S4 (see the
	// self-managed enterprise count). The 1491 was 1450 + the forty-one
	// actions of R-ROUTE layer S3 (see the
	// self-managed enterprise count). The 1450 was 1419 + the thirty-one
	// actions of R-ROUTE layer S2 (see the
	// self-managed enterprise count). The 1419 was 1388 + the thirty-one
	// actions of R-ROUTE layer S1 (see the self-managed enterprise count).
	// The 1388 was 1237 + the hundred and fifty-one actions of R-ROUTE wave 5
	// (see the self-managed enterprise count). The 1237 was 1199 + the
	// thirty-eight actions of R-ROUTE wave 4 (see the
	// self-managed enterprise count). The 1199 was 1198 +
	// project.clear_runner_cache (Free, client-go v3.60.0). The 1198 was 1149 +
	// the forty-nine actions of R-ROUTE wave 3 (see the
	// self-managed enterprise count). The 1149
	// was 1126 + the twenty-three actions of R-ROUTE wave 2 (see the
	// self-managed enterprise count). The 1126
	// was 1124 + dependency.project_export_create and
	// dependency.group_export_create (Ultimate, issue 1632). The 1124 was
	// 1123 + dora_metrics.deployment_frequency (Ultimate, issue 1630).
	// The 1123 was 1121 + feature_flags.feature_flag_settings_get and
	// feature_flags.feature_flag_settings_update (Free, GitLab 19.4, issue
	// 1626). The 1115 was 1114 + orbit.grep (GitLab.com Premium, issue 1586).
	// The 1121 was 1115 + orbit.update, orbit.start_trial,
	// orbit.instance_start_trial, orbit.exclude_group, orbit.unexclude_group and
	// orbit.update_settings (GitLab.com Premium mutations, issue 1590). The
	// 1114 was 1113 + orbit.context (GitLab.com Premium, issue 1587). The
	// 1113 was 1112 + orbit.named_query (GitLab.com Premium, issue 1209). The
	// 1112 was 1106 + orbit.query_templates, orbit.response_format,
	// orbit.command_list, orbit.skill_list, orbit.skill_get and
	// orbit.skill_file (GitLab.com Premium, issue 1209). The 1106 was 1105 +
	// environment.stop_stale (Free, client-go v3.45.0). The 1105 was 1103 + group.group_upload and group.shared_project_delete (Free,
	// client-go v3.42.0). The 1103 was 1101 + runner.reset_token_by_token and
	// runner.router_discovery (Free, client-go v3.18.0). The 1101 was 1098 +
	// project.milestone_promote,
	// pipeline.resource_group_current_job (Free) and
	// project.milestone_burndown (Premium), client-go v3.18.0 and v3.19.0.
	// The 1098 was 1096 + group.service_account_get and project.service_account_get
	// (Free, GitLab 19.4). The 1096 was 1095 + package.get (Free, client-go
	// v3.14.0), and the 1095 was 1083
	// + 12 achievement actions (Free, client-go v2.64.0), and the 1083 was
	// 1075 + 7 work item saved view actions (Free, client-go v2.62.0)
	// + 1 Dependency Firewall package evaluation (Premium).
	expectedGitLabComEnterpriseCatalogActions = 1705
)

// TestActionCatalog_BaselineCountsDoNotRegress covers ActionCatalog with table-driven subtests for baseline counts do not regress.
func TestActionCatalog_BaselineCountsDoNotRegress(t *testing.T) {
	testCases := []struct {
		name       string
		client     *gitlabclient.Client
		enterprise bool
		want       int
	}{
		{name: "base", want: expectedBaseDynamicCatalogActions},
		{name: "self-managed enterprise", enterprise: true, want: expectedEnterpriseDynamicCatalogActions},
		{name: "gitlab.com enterprise", client: newGitLabDotComClient(t), enterprise: true, want: expectedGitLabComEnterpriseCatalogActions},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			catalog := mustBuildDynamicActionCatalogForTest(t, tc.client, tc.enterprise)
			if got := catalog.CountActions(); got != tc.want {
				t.Fatalf("dynamic catalog action count = %d, want %d", got, tc.want)
			}
		})
	}

	t.Run("free on an enterprise edition build", func(t *testing.T) {
		catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
		catalog, err := dynamictools.AddStandaloneCatalog(catalog, nil, dynamictools.StandaloneOptions{})
		if err != nil {
			t.Fatalf("AddStandaloneCatalog() error = %v", err)
		}
		if got := catalog.CountActions(); got != expectedFreeEnterpriseBuildCatalogActions {
			t.Errorf("dynamic catalog action count = %d, want %d", got, expectedFreeEnterpriseBuildCatalogActions)
		}
	})
}

// enterpriseBuildActions are the actions only an Enterprise Edition build has
// and no license is needed for (ADR-0028), with whether GitLab.com serves them.
// Community Edition mounts none of their routes and answers each with a 404.
var enterpriseBuildActions = map[actioncatalog.ActionID]bool{
	"access.token_exchange":                        true,
	"admin.license_add":                            false,
	"admin.license_delete":                         false,
	"admin.license_get":                            false,
	"admin.license_get_by_id":                      false,
	"admin.license_list":                           false,
	"admin.license_refresh_billable_users":         false,
	"admin.license_usage_export":                   false,
	"group.group_billable_member_indirect_list":    true,
	"group.group_billable_member_memberships_list": true,
	"group.group_billable_member_remove":           true,
	"group.group_billable_members_list":            true,
	"group.group_member_approve":                   true,
	"group.group_member_approve_all":               true,
	"group.group_member_state_update":              true,
	"group.group_pending_member_list":              true,
	"merge_request.create_ci_config":               true,
	"release.evidence_create":                      true,
	"storage_move.get_group":                       true,
	"storage_move.get_group_for_group":             true,
	"storage_move.retrieve_all_group":              true,
	"storage_move.retrieve_group":                  true,
	"storage_move.schedule_all_group":              true,
	"storage_move.schedule_group":                  true,
}

// TestActionCatalog_EnterpriseBuildOnly_IsServedByTheBuildAndNotByTheTier holds
// the actions only an Enterprise Edition build has to the instances that have
// them: absent at Free from a Community Edition instance and from one whose
// build nobody read, present at every tier on an Enterprise Edition build, and
// GitLab.com's only where GitLab documents them there. No other action moves
// with the build but the ones registration features open there.
func TestActionCatalog_EnterpriseBuildOnly_IsServedByTheBuildAndNotByTheTier(t *testing.T) {
	dotcom := newGitLabDotComClient(t)
	community := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity})
	unread := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free})
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise})
	ultimate := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate})
	hosted := mustBuildActionCatalog(t, dotcom, ActionCatalogOptions{Tier: edition.Free})
	for id, onDotCom := range enterpriseBuildActions {
		t.Run(string(id), func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				catalog *actioncatalog.Catalog
				want    bool
			}{
				{name: "Community Edition", catalog: community},
				{name: "a build nobody read", catalog: unread},
				{name: "Enterprise Edition without a license", catalog: free, want: true},
				{name: "Ultimate", catalog: ultimate, want: true},
				{name: "GitLab.com Free", catalog: hosted, want: onDotCom},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if _, served := tc.catalog.Action(id); served != tc.want {
						t.Errorf("served = %t, want %t", served, tc.want)
					}
				})
			}
		})
	}
	for _, action := range free.Actions() {
		_, onCommunity := community.Action(action.ID)
		_, onUnread := unread.Action(action.ID)
		if _, marked := enterpriseBuildActions[action.ID]; !marked && !action.RegistrationFeatures && (!onCommunity || !onUnread) {
			t.Errorf("%s is withheld by the build (Community Edition %t, unread %t) and is not among the actions that build alone has", action.ID, onCommunity, onUnread)
		}
	}
}

// TestActionCatalog_GitLabDotComAdministration_IsServedThereAtFree holds the
// storage limit exclusions and the experiments to GitLab.com, whose operators
// alone GitLab's API pages offer them to, on every tier: GitLab checks no
// license for them, and a self-managed instance is refused them all.
func TestActionCatalog_GitLabDotComAdministration_IsServedThereAtFree(t *testing.T) {
	hosted := mustBuildActionCatalog(t, newGitLabDotComClient(t), ActionCatalogOptions{Tier: edition.Free})
	ultimate := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate})
	for _, id := range []actioncatalog.ActionID{
		"admin.storage_limit_exclusion_list", "admin.storage_limit_exclusion_create", "admin.storage_limit_exclusion_delete",
		"admin.experiment_list", "admin.experiment_assignment_get", "admin.experiment_assignment_create",
		"admin.experiment_assignment_delete", "admin.experiment_cache_delete",
	} {
		t.Run(string(id), func(t *testing.T) {
			if _, served := hosted.Action(id); !served {
				t.Error("not served on GitLab.com at Free")
			}
			if _, served := ultimate.Action(id); served {
				t.Error("served on a self-managed instance, where GitLab refuses it")
			}
		})
	}
}

// enterpriseBuildInputs are the params only an Enterprise Edition build takes,
// with no license needed to send them, by the action that offers them, one
// below the root by its path. A Community Edition instance drops every one of
// them and answers with success.
var enterpriseBuildInputs = map[actioncatalog.ActionID][]string{
	"branch.protect":            {"allowed_to_push[].access_level", "allowed_to_merge"},
	"branch.update_protected":   {"allowed_to_push[].access_level", "allowed_to_merge"},
	"tag.protect":               {"allowed_to_create[].access_level"},
	"merge_request.list":        {"approved_by_ids", "approved_by_usernames"},
	"merge_request.list_global": {"approved_by_ids", "approved_by_usernames"},
	"merge_request.list_group":  {"approved_by_ids", "approved_by_usernames"},
	"group.create": append([]string{
		"membership_lock", "shared_runners_minutes_limit", "extra_shared_runners_minutes_limit",
	}, groupDuoInputs...),
	"group.update": append([]string{
		"membership_lock", "shared_runners_minutes_limit", "extra_shared_runners_minutes_limit",
		"duo_features_enabled", "lock_duo_features_enabled",
		"amazon_q_auto_review_enabled", "auto_duo_code_review_enabled", "duo_code_review_decisions_enabled",
		"duo_code_review_level_allowed", "duo_code_review_default_level", "duo_core_features_enabled",
		"model_prompt_cache_enabled", "duo_template_project_id", "enabled_foundational_flows",
		"create_code_review_flow_consent", "foundational_agents_statuses", "duo_namespace_access_rules",
	}, groupDuoInputs...),
	"search.code":   {"num_context_lines"},
	"search.issues": {"fields", "author_username", "not_author_username", "label_name"},
	"search.merge_requests": {
		"fields", "author_username", "not_author_username", "label_name",
		"source_branch", "not_source_branch", "target_branch", "not_target_branch",
	},
	"group.group_member_edit":    {"member_role_id"},
	"group.member_direct_list":   {"skip_users", "show_seat_info"},
	"group.members":              {"show_seat_info"},
	"project.member_edit":        {"member_role_id"},
	"project.member_direct_list": {"skip_users", "show_seat_info"},
	"project.members":            {"show_seat_info"},
	"project.create":             {"auto_duo_code_review_enabled"},
	"project.create_for_user":    {"auto_duo_code_review_enabled"},
	"project.update": {
		"auto_duo_code_review_enabled", "duo_code_review_decisions_enabled", "duo_code_review_level_allowed",
		"duo_code_review_default_level",
	},
	"project.list":               {"include_hidden"},
	"project.list_forks":         {"include_hidden"},
	"project.list_user_projects": {"include_hidden"},
	"project.list_user_starred":  {"include_hidden"},
	"project.mirror_add":         {"mirror_branch_regex"},
	"project.mirror_edit":        {"mirror_branch_regex"},
	"project.integration_set_jira": {
		"jira_check_enabled", "jira_exists_check_enabled", "jira_assignee_check_enabled",
		"jira_status_check_enabled", "jira_allowed_statuses_as_string",
	},
	"user.list":   {"skip_ldap"},
	"user.modify": {"extra_shared_runners_minutes_limit", "policy_advanced_editor", "shared_runners_minutes_limit"},
	"user.notification_global_update": {
		"approver", "service_account_failed_pipeline", "service_account_fixed_pipeline", "service_account_success_pipeline",
	},
	"user.notification_project_update": {
		"approver", "service_account_failed_pipeline", "service_account_fixed_pipeline", "service_account_success_pipeline",
	},
	"user.notification_group_update": {
		"service_account_failed_pipeline", "service_account_fixed_pipeline", "service_account_success_pipeline",
	},
	"user.preferences_update":    {"policy_advanced_editor"},
	"admin.sidekiq_queue_delete": {"ai_resource"},
}

// registrationFeatureActions are the paid actions GitLab also gives a
// self-managed Enterprise Edition without a license once an administrator turns
// registration features on: repository_mirrors, group_webhooks, group_wikis and
// feature_flags_related_issues, all among the features with _WITH_USAGE_PING in
// ee/app/models/gitlab_subscriptions/features.rb at v19.7.0-ee.
var registrationFeatureActions = []actioncatalog.ActionID{
	"project.pull_mirror_get", "project.pull_mirror_configure", "project.start_mirroring",
	"group.hook_list", "group.hook_get", "group.hook_add", "group.hook_edit", "group.hook_delete", "group.hook_test",
	"group.hook_resend_event", "group.hook_event_list",
	"group.hook_set_custom_header", "group.hook_delete_custom_header",
	"group.hook_set_url_variable", "group.hook_delete_url_variable",
	"group.wiki_list", "group.wiki_get", "group.wiki_create", "group.wiki_edit", "group.wiki_delete",
	"group.wiki_note_list", "group.wiki_note_get", "group.wiki_note_create", "group.wiki_note_update", "group.wiki_note_delete",
	"group.wiki_upload_attachment",
	// Not the group's list: a group's work items are epics, which need the
	// license whatever is turned on.
	"issue.work_item_feature_flag_list", "issue.namespace_work_item_feature_flag_list",
}

// registrationFeatureInputs are the params of the same kind, by the action that
// offers them: the features above with merge_pipelines, scoped_issue_board,
// group_ip_restriction and custom_file_templates_for_namespace.
var registrationFeatureInputs = map[actioncatalog.ActionID][]string{
	"project.create":          {"mirror", "mirror_trigger_builds"},
	"project.create_for_user": {"mirror", "mirror_trigger_builds"},
	"project.update": {
		"mirror", "mirror_trigger_builds", "mirror_user_id", "only_mirror_protected_branches",
		"mirror_overwrites_diverged_branches", "mirror_branch_regex", "import_url", "confirm", "merge_pipelines_enabled",
	},
	"project.board_update":     {"assignee_id", "milestone_id", "labels", "weight"},
	"group.group_board_update": {"assignee_id", "milestone_id", "labels", "weight"},
	"group.create":             {"wiki_access_level"},
	"group.update":             {"wiki_access_level", "ip_restriction_ranges", "file_template_project_id"},
	"group.list":               {"repository_storage"},
	"group.subgroups":          {"repository_storage"},
	// The two lists of a group share one input.
	"group.subgroup_direct_list":    {"repository_storage"},
	"template.project_template_get": {"source_template_project_id"},
}

// gitLabDotComInputs are the params GitLab gives GitLab.com alone, whatever the
// license of another instance (Gitlab::Saas), by the action that offers them.
var gitLabDotComInputs = map[actioncatalog.ActionID][]string{
	"group.create":               gitLabDotComAISettings,
	"group.update":               append([]string{"web_based_commit_signing_enabled"}, gitLabDotComAISettings...),
	"project.update":             {"web_based_commit_signing_enabled"},
	"admin.sidekiq_queue_delete": {"subscription_plan"},
}

// gitLabDotComAISettings are the AI settings of a group GitLab reads on
// GitLab.com alone: another instance drops them or reads its own setting.
var gitLabDotComAISettings = []string{
	"ai_settings_attributes.allow_all_unix_sockets",
	"ai_settings_attributes.allow_project_extension",
	"ai_settings_attributes.auto_model_routing_enabled",
	"ai_settings_attributes.duo_agent_platform_enabled",
	"ai_settings_attributes.duo_workflow_file_attachments_enabled",
	"ai_settings_attributes.foundational_agents_default_enabled",
	"ai_settings_attributes.include_recommended_allowed",
	"ai_settings_attributes.minimum_access_level_execute",
	"ai_settings_attributes.minimum_access_level_execute_async",
	"ai_settings_attributes.require_sandbox",
	"ai_settings_attributes.web_search_enabled",
}

// needCatalogs are the catalogs of the instances a need tells apart, by name.
func needCatalogs(t *testing.T) map[string]*actioncatalog.Catalog {
	t.Helper()
	hosted := newGitLabDotComClient(t)
	return map[string]*actioncatalog.Catalog{
		"ce":              mustBuildActionCatalog(t, nil, ActionCatalogOptions{Build: edition.BuildCommunity}),
		"unread":          mustBuildActionCatalog(t, nil, ActionCatalogOptions{}),
		"ee":              mustBuildActionCatalog(t, nil, ActionCatalogOptions{Build: edition.BuildEnterprise}),
		"premium":         mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium}),
		"ultimate":        mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate}),
		"dotcom":          mustBuildActionCatalog(t, hosted, ActionCatalogOptions{}),
		"dotcom ultimate": mustBuildActionCatalog(t, hosted, ActionCatalogOptions{Tier: edition.Ultimate}),
	}
}

// TestActionCatalog_RegistrationFeatures_AreOfferedToAnUnlicensedEnterpriseEdition
// holds what registration features open to the instances that may have it: an
// unlicensed Enterprise Edition, whose administrator may have turned them on,
// and a paid tier, and never Community Edition, an instance whose build nobody
// read or a free GitLab.com group, whose plan GitLab asks besides. The mark and
// the need are held to the tables both ways, and every action says its
// condition.
func TestActionCatalog_RegistrationFeatures_AreOfferedToAnUnlicensedEnterpriseEdition(t *testing.T) {
	catalogs := needCatalogs(t)
	served := map[string]bool{"ee": true, "premium": true, "ultimate": true, "dotcom ultimate": true}
	for name, catalog := range catalogs {
		t.Run(name, func(t *testing.T) {
			for _, id := range registrationFeatureActions {
				if _, ok := catalog.Action(id); ok != served[name] {
					t.Errorf("%s is served = %t, want %t", id, ok, served[name])
				}
			}
			assertInputsOffered(t, catalog, registrationFeatureInputs, served[name])
		})
	}
	assertRegistrationFeaturesMarked(t, catalogs)
}

// assertInputsOffered checks that a catalog offers every input of a table, or
// none of them.
func assertInputsOffered(t *testing.T, catalog *actioncatalog.Catalog, inputs map[actioncatalog.ActionID][]string, want bool) {
	t.Helper()
	for id, fields := range inputs {
		for _, field := range fields {
			if got := actionHasInputProp(t, catalog, id, field); got != want {
				t.Errorf("%s offers %q = %t, want %t", id, field, got, want)
			}
		}
	}
}

// assertRegistrationFeaturesMarked holds the marks and the needs of the
// catalogs to the tables of registration features, and every marked action to
// saying its condition.
func assertRegistrationFeaturesMarked(t *testing.T, catalogs map[string]*actioncatalog.Catalog) {
	t.Helper()
	for _, action := range catalogs["ultimate"].Actions() {
		if marked := slices.Contains(registrationFeatureActions, action.ID); marked != action.RegistrationFeatures {
			t.Errorf("%s is marked as a registration feature = %t, want %t", action.ID, action.RegistrationFeatures, marked)
		}
		if action.RegistrationFeatures && (!strings.Contains(action.Usage, "registration features") || !strings.Contains(action.IndividualTool.Description, "registration features")) {
			t.Errorf("%s does not say in its usage and its description that registration features open it", action.ID)
		}
	}
	for _, action := range catalogs["ce"].Actions() {
		for field, needs := range action.Route.TierPruned {
			_, _, isValue := toolutil.CutValuePath(field)
			if needs == toolutil.NeedsRegistrationFeatures && !isValue && !slices.Contains(registrationFeatureInputs[action.ID], field) {
				t.Errorf("%s %q is pruned as a registration feature and is not in the table", action.ID, field)
			}
		}
	}
}

// TestActionCatalog_WhatGitLabDotComAloneHas_IsOfferedNowhereElse holds what
// Gitlab::Saas keeps to GitLab.com to that instance: no self-managed one is
// offered it, whatever its license, and a call sending it anyway is refused
// with words that say so and ask nobody for a license. GitLab.com keeps it.
func TestActionCatalog_WhatGitLabDotComAloneHas_IsOfferedNowhereElse(t *testing.T) {
	catalogs := needCatalogs(t)
	const workday, registry, federation = "slug=workday", "slug=google-cloud-platform-artifact-registry", "slug=google-cloud-platform-workload-identity-federation"
	values := map[actioncatalog.ActionID][]string{
		"project.integration_get":          {registry, federation},
		"project.integration_set":          {registry, federation},
		"project.integration_delete":       {registry, federation},
		"project.integration_get_group":    {workday, federation},
		"project.integration_set_group":    {workday, federation},
		"project.integration_delete_group": {workday, federation},
	}
	for name, catalog := range catalogs {
		t.Run(name, func(t *testing.T) {
			hosted := strings.HasPrefix(name, "dotcom")
			assertInputsOffered(t, catalog, gitLabDotComInputs, hosted)
			assertValuesRefused(t, catalog, values, func(path string) bool {
				return !hosted || (path == workday && name != "dotcom ultimate")
			})
		})
	}
	action, _ := catalogs["ultimate"].Action("project.integration_set_group")
	refusal := toolutil.TierPrunedParamsRefusal("gitlab_project/integration_set_group", action.Route, []string{workday}, edition.Served{Tier: edition.Ultimate, Pinned: true, Build: edition.BuildEnterprise}, true)
	text := refusal.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "this instance is not GitLab.com") || strings.Contains(text, "GITLAB_MCP_TIER") || strings.Contains(text, "without a license as well") {
		t.Errorf("the refusal of workday on a licensed self-managed instance reads %q", text)
	}
}

// assertValuesRefused checks which of the values of a table a catalog refuses.
func assertValuesRefused(t *testing.T, catalog *actioncatalog.Catalog, values map[actioncatalog.ActionID][]string, want func(path string) bool) {
	t.Helper()
	for id, paths := range values {
		action, ok := catalog.Action(id)
		if !ok {
			t.Fatalf("%s is not in the catalog", id)
		}
		for _, path := range paths {
			if _, refused := action.Route.TierPruned[path]; refused != want(path) {
				t.Errorf("%s refuses %s = %t, want %t", id, path, refused, want(path))
			}
		}
	}
}

// groupDuoInputs are the GitLab Duo settings a group create and a group update
// both take.
var groupDuoInputs = []string{
	"ai_settings_attributes", "duo_availability", "experiment_features_enabled", "duo_auto_mode_availability",
	"duo_code_suggestions_availability", "duo_custom_agents_availability", "duo_custom_flows_availability",
	"duo_external_agents_availability", "duo_foundational_flows_availability", "duo_scheduled_automations_availability",
	"tool_approval_for_session_availability",
}

// TestActionCatalog_EnterpriseBuildInputs_AreOfferedByTheBuildAndNotByTheTier
// holds every param only an Enterprise Edition build takes to the schemas of
// the instances that take it: offered at Free on that build and on GitLab.com,
// and left out on Community Edition and where nobody read the build, whose
// schemas name it as pruned with the build it needs. The table is held to the
// tags both ways: a param pruned for the build and missing here fails too.
func TestActionCatalog_EnterpriseBuildInputs_AreOfferedByTheBuildAndNotByTheTier(t *testing.T) {
	community := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity})
	unread := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free})
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise})
	hosted := mustBuildActionCatalog(t, newGitLabDotComClient(t), ActionCatalogOptions{Tier: edition.Free})
	for id, fields := range enterpriseBuildInputs {
		t.Run(string(id), func(t *testing.T) {
			for _, field := range fields {
				if actionHasInputProp(t, community, id, field) || actionHasInputProp(t, unread, id, field) {
					t.Errorf("%q is offered on Community Edition or where nobody read the build", field)
				}
				if !actionHasInputProp(t, free, id, field) || !actionHasInputProp(t, hosted, id, field) {
					t.Errorf("%q is not offered on an Enterprise Edition build at Free", field)
				}
			}
		})
	}
	for _, action := range community.Actions() {
		// Its settings are keys of an object rather than fields with a tag,
		// and the settings package holds that list to GitLab's.
		if action.ID == "admin.settings_update" {
			continue
		}
		for field, needs := range action.Route.TierPruned {
			// One value of a param is held by the test of the closed lists.
			_, _, isValue := toolutil.CutValuePath(field)
			if needs == toolutil.NeedsEnterpriseBuild && !isValue && !slices.Contains(enterpriseBuildInputs[action.ID], field) {
				t.Errorf("%s %q is pruned for the build and is not in the table", action.ID, field)
			}
		}
	}
}

// openValueParams are the params a route says one value of needs something and
// whose schema closes no list of them: a call of either names an integration,
// whose slug the schema leaves open because GitLab adds one with every
// release. The refusal of the value is held all the same.
var openValueParams = []string{"slug"}

// TestActionCatalog_ValuesOfAClosedList_AreOfferedWhereTheInstanceHasThem holds
// every value a route says not every instance takes to the instances that take
// it (FA-D1): on each build and tier the served enum offers it, or the call that
// sends it is refused, and never both or neither. The description and the
// guidance of the param do not write a level the enum lost, since no client is
// served an enum of integers and the text is where it reads one.
func TestActionCatalog_ValuesOfAClosedList_AreOfferedWhereTheInstanceHasThem(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts ActionCatalogOptions
	}{
		{name: "Community Edition", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity}},
		{name: "a build nobody read", opts: ActionCatalogOptions{Tier: edition.Free}},
		{name: "Enterprise Edition without a license", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise}},
		{name: "Premium", opts: ActionCatalogOptions{Tier: edition.Premium}},
		{name: "Ultimate", opts: ActionCatalogOptions{Tier: edition.Ultimate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			judged := 0
			for _, action := range mustBuildActionCatalog(t, nil, tc.opts).Actions() {
				for path, need := range action.Route.MemberNeeds {
					if _, _, isValue := toolutil.CutValuePath(path); !isValue {
						continue
					}
					judged++
					assertValueOfferedWhereServed(t, action, path, toolutil.ServesNeed(need, tc.opts.Tier, tc.opts.Build))
				}
			}
			if judged == 0 {
				t.Error("no route says a value needs anything")
			}
		})
	}
}

// TestActionCatalog_ValuesNoTierAloneGates_SayWhatTheyNeed pins the values an
// instance can have without the license a page of GitLab, or the name of the
// feature, would put them at: GitGuardian asks for none, the GitHub integration
// and advanced search come with registration features as well
// (FEATURES_WITH_USAGE_PING in ee/app/models/gitlab_subscriptions/features.rb),
// the first asked of the project and the second of the instance, and a flow of
// the Duo Agent Platform runs on Free with GitLab Credits. Exact code search
// beside them does need a license, and workday and the Google Cloud ones are
// GitLab.com's, the first with Ultimate.
func TestActionCatalog_ValuesNoTierAloneGates_SayWhatTheyNeed(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate})
	for _, tc := range []struct {
		id    actioncatalog.ActionID
		value string
		need  string
	}{
		{"project.integration_get", "slug=git-guardian", toolutil.NeedsEnterpriseBuild},
		{"project.integration_get", "slug=github", toolutil.NeedsRegistrationFeatures},
		{"project.integration_get", "slug=google-cloud-platform-artifact-registry", toolutil.NeedsGitLabDotCom},
		{"project.integration_get_group", "slug=workday", toolutil.NeedsGitLabDotComUltimate},
		{"search.code", "search_type=advanced", toolutil.NeedsInstanceRegistrationFeatures},
		{"search.code", "search_type=zoekt", "premium"},
		{"user.todo_list", "action=duo_workflow_input_required", toolutil.NeedsEnterpriseBuild},
		{"user.todo_list", "type=Ai::DuoWorkflows::Workflow", toolutil.NeedsEnterpriseBuild},
		{"user.todo_list", "action=duo_pro_access_granted", "premium"},
	} {
		t.Run(string(tc.id)+" "+tc.value, func(t *testing.T) {
			action, ok := catalog.Action(tc.id)
			if !ok {
				t.Fatalf("%s is not in the catalog", tc.id)
			}
			if got := action.Route.MemberNeeds[tc.value]; got != tc.need {
				t.Errorf("%s needs %q for %s, want %q", tc.id, got, tc.value, tc.need)
			}
		})
	}
}

// assertValueOfferedWhereServed holds one value of action, named by its path,
// to whether the instance serves it: its schema offers it, a call sending it
// goes on, and the text of its param writes it when it is a level, or none of
// the three.
func assertValueOfferedWhereServed(t *testing.T, action actioncatalog.Action, path string, serves bool) {
	t.Helper()
	param, value, _ := toolutil.CutValuePath(path)
	property, offered := schemaPropertyAt(action.Route.InputSchema, path)
	if offered != serves && !slices.Contains(openValueParams, param) {
		t.Errorf("%s offers %s = %t, want %t", action.ID, path, offered, serves)
	}
	if refused := action.Route.TierPruned[path] == action.Route.MemberNeeds[path]; refused == serves {
		t.Errorf("%s refuses %s = %t, want %t", action.ID, path, refused, !serves)
	}
	texts := fmt.Sprint(property["description"], " ", action.Route.ParameterGuidance[param].ValueSource)
	written := strings.Contains(strings.ReplaceAll(texts, "(", " "), " "+value+"=")
	if _, err := strconv.Atoi(value); err == nil && written != serves {
		t.Errorf("%s writes the level of %s = %t, want %t: %s", action.ID, path, written, serves, texts)
	}
}

// TestActionCatalog_InstanceSettings_AreOfferedWhereTheInstanceHasThem holds
// the settings the update's schema describes to the instances that have them
// (FA-D1): each is offered on exactly the builds and tiers that take it, and one
// no instance goes without is offered on all of them. The update's settings are
// the keys of a free-form object, which no tag can give to an edition.
func TestActionCatalog_InstanceSettings_AreOfferedWhereTheInstanceHasThem(t *testing.T) {
	needs := settings.EditionNeeds()
	for _, tc := range []struct {
		name string
		opts ActionCatalogOptions
	}{
		{name: "Community Edition", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity}},
		{name: "a build nobody read", opts: ActionCatalogOptions{Tier: edition.Free}},
		{name: "Enterprise Edition without a license", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise}},
		{name: "Premium", opts: ActionCatalogOptions{Tier: edition.Premium}},
		{name: "Ultimate", opts: ActionCatalogOptions{Tier: edition.Ultimate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action, ok := mustBuildActionCatalog(t, nil, tc.opts).Action("admin.settings_update")
			if !ok {
				t.Fatal("admin.settings_update is not in the catalog")
			}
			properties, _ := action.Route.InputSchema["properties"].(map[string]any)
			object, _ := properties["settings"].(map[string]any)
			offered, _ := object["properties"].(map[string]any)
			for name := range settings.UpdateSettingsProperties() {
				need, gated := needs["settings."+name]
				want := !gated || toolutil.ServesNeed(need, tc.opts.Tier, tc.opts.Build)
				if _, got := offered[name]; got != want {
					t.Errorf("%s is offered = %t, want %t", name, got, want)
				}
			}
			for path, need := range needs {
				if _, pruned := action.Route.TierPruned[path]; pruned == toolutil.ServesNeed(need, tc.opts.Tier, tc.opts.Build) {
					t.Errorf("a call sending %s is refused = %t, and it needs %s", path, pruned, need)
				}
			}
		})
	}
}

// sampleOutput returns a value of rt with every list holding one entry and
// every pointer to an object set, to the depth a type that holds itself allows,
// and every other field at its zero, which is what client-go decodes an answer
// into where GitLab sent none of them. A field a tag marks is left alone.
func sampleOutput(rt reflect.Type, depth int) reflect.Value {
	value := reflect.New(rt).Elem()
	if depth == 0 {
		return value
	}
	switch rt.Kind() {
	case reflect.Pointer:
		if rt.Elem().Kind() == reflect.Struct {
			value.Set(reflect.New(rt.Elem()))
			value.Elem().Set(sampleOutput(rt.Elem(), depth-1))
		}
	case reflect.Slice:
		value.Set(reflect.Append(value, sampleOutput(rt.Elem(), depth-1)))
	case reflect.Struct:
		for field := range rt.Fields() {
			if field.IsExported() && field.Tag.Get("tier") == "" && field.Tag.Get("build") == "" {
				value.FieldByIndex(field.Index).Set(sampleOutput(field.Type, depth-1))
			}
		}
	}
	return value
}

// statedPaths returns every path of a decoded JSON document, spelled as
// [toolutil.TierPrunedFields] spells one.
func statedPaths(document any, prefix string, paths map[string]bool) {
	switch node := document.(type) {
	case map[string]any:
		for name, value := range node {
			paths[prefix+name] = true
			statedPaths(value, prefix+name+".", paths)
		}
	case []any:
		for _, entry := range node {
			statedPaths(entry, strings.TrimSuffix(prefix, ".")+"[].", paths)
		}
	}
}

// publishedPaths returns every path the answer of action states when GitLab
// sent none of what it holds, each object and list at any depth aside, which
// [sampleOutput] fills in.
func publishedPaths(t *testing.T, action actioncatalog.Action) map[string]bool {
	t.Helper()
	formatted := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}
	route := action.Route
	route.EmbeddedResource = ""
	_, structured := toolutil.FinishToolResult(formatted, sampleOutput(route.OutputType, 8).Interface(), route, nil)
	encoded, err := json.Marshal(structured)
	if err != nil {
		t.Fatalf("encoding the output of %s: %v", action.ID, err)
	}
	var document any
	if err = json.Unmarshal(encoded, &document); err != nil {
		t.Fatalf("decoding the output of %s: %v", action.ID, err)
	}
	paths := map[string]bool{}
	statedPaths(document, "", paths)
	return paths
}

// TestActionCatalog_EnterpriseEdition_StatesNoFieldItsLicenseLacks holds the
// answer of every action an Enterprise Edition serves to what its license has
// GitLab send. A field tagged for a higher tier is one GitLab leaves out there,
// and the answer of an edition that may send it says nothing about which it
// was, so the field itself has to tell a key nobody sent from a zero GitLab
// answered: a pointer read off the captured response (ADR-0021), or an
// omission where the zero says nothing. A field that writes its zero states a
// fact about the group or the user nobody gave.
func TestActionCatalog_EnterpriseEdition_StatesNoFieldItsLicenseLacks(t *testing.T) {
	for _, tier := range []edition.Tier{edition.Free, edition.Premium} {
		t.Run(tier.String(), func(t *testing.T) {
			judged := 0
			for _, action := range mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise}).Actions() {
				lacks := toolutil.TierPrunedFields(action.Route.OutputType, tier, edition.BuildEnterprise)
				if len(lacks) == 0 {
					continue
				}
				judged += len(lacks)
				t.Run(string(action.ID), func(t *testing.T) {
					stated := publishedPaths(t, action)
					for path := range lacks {
						if stated[path] {
							t.Errorf("%s states %s although this license has GitLab send no such key: make the field a pointer "+
								"read off the captured response, with omitempty", action.ID, path)
						}
					}
				})
			}
			if judged == 0 {
				t.Error("no output has a field of a higher tier, so this test holds nothing")
			}
		})
	}
}

// TestActionCatalog_CommunityEdition_StatesNoFieldOnlyAnEnterpriseEditionSends
// holds the answer of every action a Community Edition serves to what its
// GitLab can send: an output whose Enterprise Edition fields hold nothing, which
// is what an answer without them decodes into, is published without them, at
// any depth. An Enterprise Edition keeps them, since GitLab may have sent the
// zero, so the same output is published whole there.
func TestActionCatalog_CommunityEdition_StatesNoFieldOnlyAnEnterpriseEditionSends(t *testing.T) {
	community := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity})
	enterprise := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise})
	held := 0
	for _, action := range community.Actions() {
		lacks := toolutil.TierPrunedFields(action.Route.OutputType, edition.Free, edition.BuildCommunity)
		if len(lacks) == 0 {
			continue
		}
		t.Run(string(action.ID), func(t *testing.T) {
			stated := publishedPaths(t, action)
			for path := range lacks {
				if stated[path] {
					t.Errorf("%s states %s, which a Community Edition never sends", action.ID, path)
				}
			}
			there, ok := enterprise.Action(action.ID)
			if !ok {
				return
			}
			whole := publishedPaths(t, there)
			for path := range action.Route.UnsentOutput {
				if !whole[path] {
					t.Errorf("%s leaves out %s on an Enterprise Edition, where GitLab may have sent its zero", action.ID, path)
				}
			}
			held += len(action.Route.UnsentOutput)
		})
	}
	if held == 0 {
		t.Error("no action has a field to leave out, so this test holds nothing")
	}
}

// TestActionCatalog_PremiumTierHidesUltimate verifies the central tier filter
// gates Ultimate-only groups out of a Premium instance while keeping Premium
// groups. A Premium catalog must sit strictly between Free and Ultimate.
func TestActionCatalog_PremiumTierHidesUltimate(t *testing.T) {
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	premium := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true})
	ultimate := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})

	if free.CountActions() >= premium.CountActions() || premium.CountActions() >= ultimate.CountActions() {
		t.Fatalf("expected free < premium < ultimate, got %d, %d, %d",
			free.CountActions(), premium.CountActions(), ultimate.CountActions())
	}
	// Ultimate-only groups are absent at Premium; Premium groups are present.
	if _, ok := premium.Group("gitlab_vulnerability"); ok {
		t.Error("gitlab_vulnerability (Ultimate) must not appear on a Premium instance")
	}
	if _, ok := ultimate.Group("gitlab_vulnerability"); !ok {
		t.Error("gitlab_vulnerability (Ultimate) must appear on an Ultimate instance")
	}
	if _, ok := premium.Group("gitlab_geo"); !ok {
		t.Error("gitlab_geo (Premium) must appear on a Premium instance")
	}
	if _, ok := free.Group("gitlab_geo"); ok {
		t.Error("gitlab_geo (Premium) must not appear on a Free instance")
	}
}

// TestCentralTierFilter_Invariants is a doc-grounded structural guardrail on the
// central tier filter. It asserts the filter's defining invariants directly from
// the catalog (no reliance on description text): a Free instance exposes no
// action carrying a paid Edition, but for the ones an unlicensed Enterprise
// Edition has with registration features turned on, a Premium instance exposes
// no Ultimate-only action, and a curated set of landmark actions land in
// exactly the right tiers.
func TestCentralTierFilter_Invariants(t *testing.T) {
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	premium := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true})
	ultimate := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})

	// Invariant 1: a Free catalog contains no action with a paid Edition that
	// registration features do not open.
	for _, a := range free.Actions() {
		if edition.TierFromEdition(a.Edition) != edition.Free && !a.RegistrationFeatures {
			t.Errorf("Free catalog leaks paid action %s (Edition=%q)", a.ID, a.Edition)
		}
	}
	// Invariant 2: a Premium catalog contains no Ultimate-only action.
	for _, a := range premium.Actions() {
		if edition.TierFromEdition(a.Edition) == edition.Ultimate {
			t.Errorf("Premium catalog leaks Ultimate action %s (Edition=%q)", a.ID, a.Edition)
		}
	}

	// Landmark actions: canonical IDs that must resolve to a specific tier. These
	// encode the audited Wave 1/2 decisions (see cmd/audit_edition_tier).
	landmarks := []struct {
		name      string
		id        actioncatalog.ActionID
		freeOK    bool // present on a Free instance
		premiumOK bool // present on a Premium instance
	}{
		{name: "core_action_on_every_tier", id: "issue.list", freeOK: true, premiumOK: true},
		{name: "basic_approval_state_is_free", id: "merge_request.approval_config", freeOK: true, premiumOK: true},
		{name: "service_accounts_are_free", id: "project.service_account_list", freeOK: true, premiumOK: true},
		{name: "epics_are_premium", id: "group.epic_list", freeOK: false, premiumOK: true},
		{name: "approval_rules_are_premium", id: "merge_request.approval_rule_create", freeOK: false, premiumOK: true},
		{name: "vulnerabilities_are_ultimate", id: "vulnerability.list", freeOK: false, premiumOK: false},
		{name: "dependencies_are_ultimate", id: "dependency.list", freeOK: false, premiumOK: false},
		{name: "security_findings_are_ultimate", id: "security_finding.list", freeOK: false, premiumOK: false},
		{name: "a_security_finding_change_is_ultimate", id: "security_finding.state_dismiss", freeOK: false, premiumOK: false},
	}
	for _, lm := range landmarks {
		t.Run(lm.name, func(t *testing.T) {
			assertLandmarkTiers(t, free, premium, ultimate, lm.id, lm.freeOK, lm.premiumOK)
		})
	}

	// Field-level (Phase 3): issue.create exists in all tiers, but its Premium
	// input fields (weight, epic_id) must be pruned from the Free schema and
	// present on Premium/Ultimate.
	for _, field := range []string{"weight", "epic_id"} {
		t.Run(field, func(t *testing.T) {
			if issueCreateHasInputProp(t, free, field) {
				t.Errorf("Free issue.create schema must not advertise Premium field %q", field)
			}
			if !issueCreateHasInputProp(t, premium, field) {
				t.Errorf("Premium issue.create schema must include field %q", field)
			}
		})
	}

	// reviewer_assignment_strategy (client-go v2.46.0) and
	// merge_train_enforcement (client-go v3.27.0) are Premium: pruned from the
	// Free project.update input schema, present on Premium. project.create
	// offers neither, since POST /projects declares neither.
	for _, field := range []string{"reviewer_assignment_strategy", "merge_train_enforcement"} {
		t.Run(field, func(t *testing.T) {
			if actionHasInputProp(t, free, "project.update", field) {
				t.Errorf("Free project.update schema must not advertise Premium field %s", field)
			}
			if !actionHasInputProp(t, premium, "project.update", field) {
				t.Errorf("Premium project.update schema must include field %s", field)
			}
			if actionHasInputProp(t, premium, "project.create", field) {
				t.Errorf("project.create schema advertises %s, which POST /projects does not declare", field)
			}
		})
	}
}

// TestCentralTierFilter_BoardScopeInputsArePremium holds the board inputs
// GitLab documents as Premium and Ultimate only to the instances the input
// schema serves them on (issue 1233). doc/api/boards.md and
// doc/api/group_boards.md mark the assignee, milestone, labels and weight a
// board update scopes the board to, and the assignee, milestone, iteration and
// status a list create makes a column of, "Premium and Ultimate only". The scope
// is also a registration feature (scoped_issue_board), so an Enterprise Edition
// without a license is offered it and Community Edition is not; the columns are
// Premium on both. A Free instance updates the
// board and leaves out the scope it was asked for, and refuses a list create
// that names no label, so a Free schema offering them invites a call whose
// answer is either a silent omission or a refusal. The fields beside them that
// every tier takes stay on the Free schema, which is what tells a tag on the
// right fields from a tag on the whole input.
func TestCentralTierFilter_BoardScopeInputsArePremium(t *testing.T) {
	community := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity, IncludeMCP: true})
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	premium := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true})
	const (
		projectBoardUpdate = actioncatalog.ActionID("project.board_update")
		groupBoardUpdate   = actioncatalog.ActionID("group.group_board_update")
		projectListCreate  = actioncatalog.ActionID("project.board_list_create")
		groupListCreate    = actioncatalog.ActionID("group.group_board_create_list")
	)
	cases := []struct {
		name        string
		id          actioncatalog.ActionID
		field       string
		premiumOnly bool
		// registration marks an input an unlicensed Enterprise Edition is
		// offered and Community Edition is not.
		registration bool
	}{
		{name: "board_update_assignee_id", id: projectBoardUpdate, field: "assignee_id", registration: true},
		{name: "board_update_milestone_id", id: projectBoardUpdate, field: "milestone_id", registration: true},
		{name: "board_update_labels", id: projectBoardUpdate, field: "labels", registration: true},
		{name: "board_update_weight", id: projectBoardUpdate, field: "weight", registration: true},
		{name: "board_update_name", id: projectBoardUpdate, field: "name"},
		{name: "board_update_hide_backlog_list", id: projectBoardUpdate, field: "hide_backlog_list"},
		{name: "board_update_hide_closed_list", id: projectBoardUpdate, field: "hide_closed_list"},
		{name: "group_board_update_assignee_id", id: groupBoardUpdate, field: "assignee_id", registration: true},
		{name: "group_board_update_milestone_id", id: groupBoardUpdate, field: "milestone_id", registration: true},
		{name: "group_board_update_labels", id: groupBoardUpdate, field: "labels", registration: true},
		{name: "group_board_update_weight", id: groupBoardUpdate, field: "weight", registration: true},
		{name: "group_board_update_name", id: groupBoardUpdate, field: "name"},
		{name: "group_board_update_hide_backlog_list", id: groupBoardUpdate, field: "hide_backlog_list"},
		{name: "group_board_update_hide_closed_list", id: groupBoardUpdate, field: "hide_closed_list"},
		{name: "board_list_create_assignee_id", id: projectListCreate, field: "assignee_id", premiumOnly: true},
		{name: "board_list_create_milestone_id", id: projectListCreate, field: "milestone_id", premiumOnly: true},
		{name: "board_list_create_iteration_id", id: projectListCreate, field: "iteration_id", premiumOnly: true},
		{name: "board_list_create_status_id", id: projectListCreate, field: "status_id", premiumOnly: true},
		{name: "board_list_create_label_id", id: projectListCreate, field: "label_id"},
		{name: "group_board_create_list_assignee_id", id: groupListCreate, field: "assignee_id", premiumOnly: true},
		{name: "group_board_create_list_milestone_id", id: groupListCreate, field: "milestone_id", premiumOnly: true},
		{name: "group_board_create_list_iteration_id", id: groupListCreate, field: "iteration_id", premiumOnly: true},
		{name: "group_board_create_list_status_id", id: groupListCreate, field: "status_id", premiumOnly: true},
		{name: "group_board_create_list_label_id", id: groupListCreate, field: "label_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := actionHasInputProp(t, free, tc.id, tc.field); got == tc.premiumOnly {
				t.Errorf("Free %s input schema advertises %q = %t, want %t", tc.id, tc.field, got, !tc.premiumOnly)
			}
			if got, want := actionHasInputProp(t, community, tc.id, tc.field), !tc.premiumOnly && !tc.registration; got != want {
				t.Errorf("Community Edition %s input schema advertises %q = %t, want %t", tc.id, tc.field, got, want)
			}
			if !actionHasInputProp(t, premium, tc.id, tc.field) {
				t.Errorf("Premium %s input schema must include %q", tc.id, tc.field)
			}
		})
	}
}

// TestCentralTierFilter_BoardColumnLimitsArePremium holds the work-in-progress
// limits of a board column to the tier GitLab sends them on.
// ee/lib/ee/api/entities/list.rb exposes max_issue_count, max_issue_weight and
// limit_metric only where list.wip_limits_available? is true, which is the
// board parent's wip_limits licensed feature, Premium in the live record, so a
// Free schema advertising the three describes keys a Free instance never
// sends. The column answers are the six actions whose output is a column at
// the top level, the only place the output prune reaches; the position beside
// the three is sent on every tier and stays on the Free schema.
func TestCentralTierFilter_BoardColumnLimitsArePremium(t *testing.T) {
	free := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	premium := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true})
	columnAnswers := []actioncatalog.ActionID{
		"project.board_list_get",
		"project.board_list_create",
		"project.board_list_update",
		"group.group_board_get_list",
		"group.group_board_create_list",
		"group.group_board_update_list",
	}
	limits := []string{"max_issue_count", "max_issue_weight", "limit_metric"}
	for _, id := range columnAnswers {
		t.Run(string(id), func(t *testing.T) {
			freeProps, _ := actionOutputSchema(t, free, id)["properties"].(map[string]any)
			premiumProps, _ := actionOutputSchema(t, premium, id)["properties"].(map[string]any)
			for _, field := range limits {
				if _, has := freeProps[field]; has {
					t.Errorf("Free %s output schema advertises %q, which GitLab sends only where work-in-progress limits are licensed", id, field)
				}
				if _, has := premiumProps[field]; !has {
					t.Errorf("Premium %s output schema must advertise %q", id, field)
				}
			}
			if _, has := freeProps["position"]; !has {
				t.Errorf("Free %s output schema lost position, which every tier sends", id)
			}
		})
	}
}

// tieredInput is one input parameter of an action and the lowest tier whose
// schema offers it.
type tieredInput struct {
	name  string
	id    actioncatalog.ActionID
	field string
	from  edition.Tier
}

// assertInputsOfferedFrom builds the catalog of each tier, Free's on an
// Enterprise Edition without a license, and holds every input in cases to the
// tiers its schema is offered at: absent below from, present from it upwards.
// An input registration features open is offered from Free there, and
// [TestActionCatalog_RegistrationFeatures_AreOfferedToAnUnlicensedEnterpriseEdition]
// holds it out of Community Edition. A tier whose catalog does not serve the action at
// all is skipped, since its schema offers nothing. Ultimate serves every
// action, so a case whose action the Ultimate catalog does not serve names no
// action at all and fails, which holds each case to at least one schema.
func assertInputsOfferedFrom(t *testing.T, cases []tieredInput) {
	t.Helper()
	tiers := []edition.Tier{edition.Free, edition.Premium, edition.Ultimate}
	catalogs := make(map[edition.Tier]*actioncatalog.Catalog, len(tiers))
	for _, tier := range tiers {
		catalogs[tier] = mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, served := catalogs[edition.Ultimate].Action(tc.id); !served {
				t.Fatalf("%s is not an action of the Ultimate catalog", tc.id)
			}
			for _, tier := range tiers {
				if _, served := catalogs[tier].Action(tc.id); !served {
					continue
				}
				if got, want := actionHasInputProp(t, catalogs[tier], tc.id, tc.field), tier >= tc.from; got != want {
					t.Errorf("%s %s input schema offers %q = %t, want %t (offered from %s)", tier, tc.id, tc.field, got, want, tc.from)
				}
			}
		})
	}
}

// TestCentralTierFilter_GroupSettingsAndFilters_AreOfferedFromTheTierGitLabHonorsThem
// holds the group parameters GitLab's API pages mark for a paid tier to the
// tier GitLab v19.5.0-ee honors them at (issue 1240). Eight of the licensed
// ones are dropped below their tier, so a schema offering them there invites
// a call GitLab answers with success and without the setting: on update the
// file template project, the IP and email domain restrictions and the three
// merge checks are removed unless the group's license carries them
// (EE::API::Groups#remove_unlicensed_params), forking protection needs the
// group_forking_protection feature, and the security reports filter of a
// group's projects needs the Ultimate security dashboard. The wiki access
// level and the repository storage filter GitLab stores and applies on every
// tier, but they only configure or find a group wiki, so they follow the group
// wiki actions (group_wikis). That feature, the file template project's and
// the IP restriction's are registration features too, so an Enterprise Edition
// without a license is offered the four. The rows GitLab honors on every tier stay on the Free schema,
// which is what tells a tag on the right fields from a tag on the whole input:
// the membership lock and the compute minute limits, which Enterprise Edition
// applies without a license check, the deletion date filter, which Community
// Edition applies, and the Duo settings, which a Free namespace with GitLab
// Credits uses.
func TestCentralTierFilter_GroupSettingsAndFilters_AreOfferedFromTheTierGitLabHonorsThem(t *testing.T) {
	assertInputsOfferedFrom(t, []tieredInput{
		{name: "create_wiki_access_level", id: "group.create", field: "wiki_access_level", from: edition.Free},
		{name: "create_membership_lock", id: "group.create", field: "membership_lock", from: edition.Free},
		{name: "create_shared_runners_minutes_limit", id: "group.create", field: "shared_runners_minutes_limit", from: edition.Free},
		{name: "create_extra_shared_runners_minutes_limit", id: "group.create", field: "extra_shared_runners_minutes_limit", from: edition.Free},
		{name: "create_ai_settings_attributes", id: "group.create", field: "ai_settings_attributes", from: edition.Free},
		{name: "update_wiki_access_level", id: "group.update", field: "wiki_access_level", from: edition.Free},
		{name: "update_file_template_project_id", id: "group.update", field: "file_template_project_id", from: edition.Free},
		{name: "update_ip_restriction_ranges", id: "group.update", field: "ip_restriction_ranges", from: edition.Free},
		{name: "update_allowed_email_domains_list", id: "group.update", field: "allowed_email_domains_list", from: edition.Premium},
		{name: "update_prevent_forking_outside_group", id: "group.update", field: "prevent_forking_outside_group", from: edition.Premium},
		{name: "update_only_allow_merge_if_pipeline_succeeds", id: "group.update", field: "only_allow_merge_if_pipeline_succeeds", from: edition.Premium},
		{name: "update_allow_merge_on_skipped_pipeline", id: "group.update", field: "allow_merge_on_skipped_pipeline", from: edition.Premium},
		{name: "update_only_allow_merge_if_all_discussions_are_resolved", id: "group.update", field: "only_allow_merge_if_all_discussions_are_resolved", from: edition.Premium},
		{name: "update_membership_lock", id: "group.update", field: "membership_lock", from: edition.Free},
		{name: "update_shared_runners_minutes_limit", id: "group.update", field: "shared_runners_minutes_limit", from: edition.Free},
		{name: "update_extra_shared_runners_minutes_limit", id: "group.update", field: "extra_shared_runners_minutes_limit", from: edition.Free},
		{name: "update_duo_features_enabled", id: "group.update", field: "duo_features_enabled", from: edition.Free},
		{name: "update_lock_duo_features_enabled", id: "group.update", field: "lock_duo_features_enabled", from: edition.Free},
		{name: "update_ai_settings_attributes", id: "group.update", field: "ai_settings_attributes", from: edition.Free},
		{name: "update_allow_personal_snippets", id: "group.update", field: "allow_personal_snippets", from: edition.Premium},
		{name: "list_repository_storage", id: "group.list", field: "repository_storage", from: edition.Free},
		{name: "list_marked_for_deletion_on", id: "group.list", field: "marked_for_deletion_on", from: edition.Free},
		{name: "subgroups_repository_storage", id: "group.subgroups", field: "repository_storage", from: edition.Free},
		{name: "subgroups_marked_for_deletion_on", id: "group.subgroups", field: "marked_for_deletion_on", from: edition.Free},
		{name: "projects_with_security_reports", id: "group.projects", field: "with_security_reports", from: edition.Ultimate},
		{name: "projects_with_issues_enabled", id: "group.projects", field: "with_issues_enabled", from: edition.Free},
	})
}

// TestCentralTierFilter_CustomMemberRoles_AreOfferedFromTheTierGitLabHonorsThem
// holds member_role_id to the tier GitLab v19.5.0-ee assigns a custom role at
// (issue 1240). Custom roles are the Ultimate custom_roles feature, and every
// route that creates a membership or a link with one drops the ID below it
// and answers with success: a member add keeps it only where the top-level
// group's custom roles are enabled (EE::Members::CreatorService#member_attributes),
// and the LDAP and SAML link creates and a group share delete it where they
// are not. A member edit stays on every tier's schema, since GitLab takes its
// null, the 0 this server sends as one, to remove a custom role on every tier
// (EE::Members::UpdateService#member_role_param_allowed?) and its description
// says that a role ID needs Ultimate.
func TestCentralTierFilter_CustomMemberRoles_AreOfferedFromTheTierGitLabHonorsThem(t *testing.T) {
	assertInputsOfferedFrom(t, []tieredInput{
		{name: "project_member_add", id: "project.member_add", field: "member_role_id", from: edition.Ultimate},
		{name: "group_member_add", id: "group.group_member_add", field: "member_role_id", from: edition.Ultimate},
		{name: "ldap_link_add", id: "group.ldap_link_add", field: "member_role_id", from: edition.Ultimate},
		{name: "saml_link_add", id: "group.saml_link_add", field: "member_role_id", from: edition.Ultimate},
		{name: "group_member_share", id: "group.group_member_share", field: "member_role_id", from: edition.Ultimate},
		{name: "share_with_group", id: "group.share_with_group", field: "member_role_id", from: edition.Ultimate},
		{name: "project_member_edit", id: "project.member_edit", field: "member_role_id", from: edition.Free},
		{name: "group_member_edit", id: "group.group_member_edit", field: "member_role_id", from: edition.Free},
		{name: "user_modify_shared_runners_minutes_limit", id: "user.modify", field: "shared_runners_minutes_limit", from: edition.Free},
		{name: "user_modify_extra_shared_runners_minutes_limit", id: "user.modify", field: "extra_shared_runners_minutes_limit", from: edition.Free},
		{name: "user_create_group_id_for_saml", id: "user.create", field: "group_id_for_saml", from: edition.Premium},
	})
}

// TestCentralTierFilter_MergeRequestApproverFilter_IsOfferedFromPremium holds
// the eligible approver filter of the three merge request lists to Premium
// (issue 1240). Enterprise Edition applies it on every tier, but it matches
// approval rules, which a project gets only through the approval rule routes,
// refused without the Premium merge_request_approvers feature, so below
// Premium it finds the rules left from a licensed time, and None answers every
// merge request. The approved-by filters stay on Free, since approving is a
// Free feature.
func TestCentralTierFilter_MergeRequestApproverFilter_IsOfferedFromPremium(t *testing.T) {
	assertInputsOfferedFrom(t, []tieredInput{
		{name: "list_approver_ids", id: "merge_request.list", field: "approver_ids", from: edition.Premium},
		{name: "list_global_approver_ids", id: "merge_request.list_global", field: "approver_ids", from: edition.Premium},
		{name: "list_group_approver_ids", id: "merge_request.list_group", field: "approver_ids", from: edition.Premium},
		{name: "list_approved_by_ids", id: "merge_request.list", field: "approved_by_ids", from: edition.Free},
		{name: "list_global_approved_by_usernames", id: "merge_request.list_global", field: "approved_by_usernames", from: edition.Free},
	})
}

// assertInputsOfferedOnNoTier builds the catalog of each tier and holds every
// input in cases absent from every schema that serves its action, which is
// what a parameter GitLab's route never reads must be. As in
// [assertInputsOfferedFrom], a case whose action the Ultimate catalog does
// not serve names no action and fails.
func assertInputsOfferedOnNoTier(t *testing.T, cases []tieredInput) {
	t.Helper()
	tiers := []edition.Tier{edition.Free, edition.Premium, edition.Ultimate}
	catalogs := make(map[edition.Tier]*actioncatalog.Catalog, len(tiers))
	for _, tier := range tiers {
		catalogs[tier] = mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, served := catalogs[edition.Ultimate].Action(tc.id); !served {
				t.Fatalf("%s is not an action of the Ultimate catalog", tc.id)
			}
			for _, tier := range tiers {
				if _, served := catalogs[tier].Action(tc.id); served && actionHasInputProp(t, catalogs[tier], tc.id, tc.field) {
					t.Errorf("%s %s input schema offers %q, which its route never reads", tier, tc.id, tc.field)
				}
			}
		})
	}
}

// TestCentralTierFilter_EpicNotification_IsOfferedWhereGitLabTakesIt holds the
// new epic notification flag to the scopes and the tier GitLab v19.5.0-ee
// takes it at (issue 1240). Enterprise Edition declares new_epic for the
// account-wide and the group settings and not for a project's
// (EE::NotificationSetting::EMAIL_EVENTS_MAPPING), so a project's schema
// offering it invited a flag Grape drops on every tier. Where it is declared
// it is stored on every tier, but an epic exists only from Premium, so it
// follows the Premium gate of the epic actions. The other event flags stay on
// every tier and every scope.
func TestCentralTierFilter_EpicNotification_IsOfferedWhereGitLabTakesIt(t *testing.T) {
	assertInputsOfferedFrom(t, []tieredInput{
		{name: "global_new_epic", id: "user.notification_global_update", field: "new_epic", from: edition.Premium},
		{name: "group_new_epic", id: "user.notification_group_update", field: "new_epic", from: edition.Premium},
		{name: "group_new_issue", id: "user.notification_group_update", field: "new_issue", from: edition.Free},
		{name: "project_new_issue", id: "user.notification_project_update", field: "new_issue", from: edition.Free},
	})
	assertInputsOfferedOnNoTier(t, []tieredInput{
		{name: "project_new_epic", id: "user.notification_project_update", field: "new_epic"},
	})
}

// TestCentralTierFilter_ProjectSettings_AreOfferedFromTheTierGitLabHonorsThem
// holds the project parameters GitLab's API pages mark for a paid tier to the
// tier GitLab v19.5.0-ee honors them at (issue 1240). Each tagged one is
// dropped or refused below its tier: the classification label, the
// deployment approval by a pipeline trigger, the Jira issue requirement and
// the pipeline cancellation role are deleted unless the instance's license
// carries their feature (EE::API::Helpers::ProjectsHelpers#filter_attributes_using_license!);
// a custom template needs the instance's custom_project_templates, without
// which a template_project_id is refused; the issue and merge request
// description templates are deleted unless the project carries
// issuable_default_templates; and every pull mirror setting needs
// admin_mirror, which needs the repository_mirrors feature: a create applies
// mirror and mirror_trigger_builds only for a caller who has it
// (EE::Projects::CreateService#setup_pull_mirroring), and an update deletes
// every pull mirror attribute, the mirror's URL included, from a caller who
// has not (verify_mirror_attrs!). repository_mirrors is also a registration
// feature, which a Free self-managed Enterprise Edition instance has with
// Service Ping and registration features turned on
// (License.feature_available?), so the mirror settings are offered there from
// Free, as merged results pipelines are. The three GitLab Duo security workflow
// switches are deleted unless the instance's license carries ai_features, an
// Ultimate feature
// (EE::API::Helpers::ProjectsHelpers#filter_duo_vulnerability_attributes!),
// which is also the tier the project read publishes them from. The built-in
// template name, the hidden project filter, which an administrator uses on
// every tier, and the automatic Duo code review stay on Free: the last follows
// the group Duo settings, which stay on every tier with a description, since a
// Free group with GitLab Credits keeps them on GitLab.com.
func TestCentralTierFilter_ProjectSettings_AreOfferedFromTheTierGitLabHonorsThem(t *testing.T) {
	cases := []tieredInput{
		{name: "update_merge_pipelines_enabled", id: "project.update", field: "merge_pipelines_enabled", from: edition.Free},
		{name: "jira_vulnerabilities_enabled", id: "project.integration_set_jira", field: "vulnerabilities_enabled", from: edition.Ultimate},
		{name: "jira_vulnerabilities_issuetype", id: "project.integration_set_jira", field: "vulnerabilities_issuetype", from: edition.Ultimate},
		{name: "jira_project_key", id: "project.integration_set_jira", field: "project_key", from: edition.Ultimate},
		{name: "jira_customize_jira_issue_enabled", id: "project.integration_set_jira", field: "customize_jira_issue_enabled", from: edition.Ultimate},
		{name: "list_include_hidden", id: "project.list", field: "include_hidden", from: edition.Free},
		{name: "update_allow_pipeline_trigger_approve_deployment", id: "project.update", field: "allow_pipeline_trigger_approve_deployment", from: edition.Premium},
		{name: "update_ci_restrict_pipeline_cancellation_role", id: "project.update", field: "ci_restrict_pipeline_cancellation_role", from: edition.Premium},
		{name: "update_external_authorization_classification_label", id: "project.update", field: "external_authorization_classification_label", from: edition.Premium},
		{name: "update_issues_template", id: "project.update", field: "issues_template", from: edition.Premium},
		{name: "update_merge_requests_template", id: "project.update", field: "merge_requests_template", from: edition.Premium},
		{name: "update_import_url", id: "project.update", field: "import_url", from: edition.Free},
		{name: "update_mirror", id: "project.update", field: "mirror", from: edition.Free},
		{name: "update_mirror_trigger_builds", id: "project.update", field: "mirror_trigger_builds", from: edition.Free},
		{name: "update_mirror_branch_regex", id: "project.update", field: "mirror_branch_regex", from: edition.Free},
		{name: "update_mirror_overwrites_diverged_branches", id: "project.update", field: "mirror_overwrites_diverged_branches", from: edition.Free},
		{name: "update_mirror_user_id", id: "project.update", field: "mirror_user_id", from: edition.Free},
		{name: "update_only_mirror_protected_branches", id: "project.update", field: "only_mirror_protected_branches", from: edition.Free},
		{name: "update_prevent_merge_without_jira_issue", id: "project.update", field: "prevent_merge_without_jira_issue", from: edition.Ultimate},
		{name: "update_auto_duo_code_review_enabled", id: "project.update", field: "auto_duo_code_review_enabled", from: edition.Free},
		{name: "update_duo_sast_fp_detection_enabled", id: "project.update", field: "duo_sast_fp_detection_enabled", from: edition.Ultimate},
		{name: "update_duo_sast_vr_workflow_enabled", id: "project.update", field: "duo_sast_vr_workflow_enabled", from: edition.Ultimate},
		{name: "update_duo_secret_detection_fp_enabled", id: "project.update", field: "duo_secret_detection_fp_enabled", from: edition.Ultimate},
	}
	// project.create_for_user embeds the create input, so both creates are
	// held to the same tiers.
	for _, id := range []actioncatalog.ActionID{"project.create", "project.create_for_user"} {
		cases = append(cases,
			tieredInput{name: string(id) + "_external_authorization_classification_label", id: id, field: "external_authorization_classification_label", from: edition.Premium},
			tieredInput{name: string(id) + "_use_custom_template", id: id, field: "use_custom_template", from: edition.Premium},
			tieredInput{name: string(id) + "_template_project_id", id: id, field: "template_project_id", from: edition.Premium},
			tieredInput{name: string(id) + "_group_with_project_templates_id", id: id, field: "group_with_project_templates_id", from: edition.Premium},
			tieredInput{name: string(id) + "_mirror", id: id, field: "mirror", from: edition.Free},
			tieredInput{name: string(id) + "_mirror_trigger_builds", id: id, field: "mirror_trigger_builds", from: edition.Free},
			tieredInput{name: string(id) + "_template_name", id: id, field: "template_name", from: edition.Free},
		)
	}
	assertInputsOfferedFrom(t, cases)
}

// TestCentralTierFilter_ProjectChecksumFilters_AreOfferedOnNoTier holds the
// repository and wiki checksum filters out of every project list's schema
// (issue 1240). GitLab's API page marks both Premium and Ultimate only, and
// Enterprise Edition declares them on every route that takes the project
// list filters (ee/lib/ee/api/helpers/projects_helpers.rb, at v19.5.0-ee),
// but nothing reads them: the finder parameters the routes build carry
// neither (EE::API::Helpers#project_finder_params_ee), so a list asked for
// the failed checksums answered every project on every tier.
func TestCentralTierFilter_ProjectChecksumFilters_AreOfferedOnNoTier(t *testing.T) {
	var cases []tieredInput
	for _, id := range []actioncatalog.ActionID{
		"project.list", "project.list_forks", "project.list_user_projects", "project.list_user_contributed", "project.list_user_starred",
	} {
		cases = append(cases,
			tieredInput{name: string(id) + "_repository_checksum_failed", id: id, field: "repository_checksum_failed"},
			tieredInput{name: string(id) + "_wiki_checksum_failed", id: id, field: "wiki_checksum_failed"},
		)
	}
	assertInputsOfferedOnNoTier(t, cases)
}

// TestCentralTierFilter_OutputSchemasArePrunedLenientlyPerTier is the output
// half of the tier filter, across the three tiers built in one process.
//
// Output pruning differs from input pruning in both directions and both are
// pinned here. It is lenient: the model-facing schema stops advertising a
// field above the instance tier, but the schema still accepts it, because
// GitLab returns those keys on lower tiers with default values and the server
// must not reject its own tool output over them. And it is per tier from one
// shared base: the three catalogs derive from the same reflected map, which is
// registered as process-lived, so a tier that prunes must derive a new map
// rather than write into the one every other tier is reading.
//
// issue.get carries one field of each paid tier at the top level of its output
// (weight is Premium, health_status is Ultimate), which is what makes it the
// action to ask.
func TestCentralTierFilter_OutputSchemasArePrunedLenientlyPerTier(t *testing.T) {
	const id = actioncatalog.ActionID("issue.get")
	catalogs := map[edition.Tier]*actioncatalog.Catalog{
		edition.Free:     mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true}),
		edition.Premium:  mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Premium, IncludeMCP: true}),
		edition.Ultimate: mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true}),
	}
	cases := []struct {
		tier       edition.Tier
		wantWeight bool // the Premium output field
		wantHealth bool // the Ultimate output field
	}{
		{tier: edition.Free},
		{tier: edition.Premium, wantWeight: true},
		{tier: edition.Ultimate, wantWeight: true, wantHealth: true},
	}
	for _, tc := range cases {
		t.Run(tc.tier.String(), func(t *testing.T) {
			schema := actionOutputSchema(t, catalogs[tc.tier], id)
			properties, _ := schema["properties"].(map[string]any)
			if _, has := properties["weight"]; has != tc.wantWeight {
				t.Errorf("%s output schema advertises weight = %t on %s, want %t", id, has, tc.tier, tc.wantWeight)
			}
			if _, has := properties["health_status"]; has != tc.wantHealth {
				t.Errorf("%s output schema advertises health_status = %t on %s, want %t", id, has, tc.tier, tc.wantHealth)
			}
			// Whatever this tier stopped advertising, it must still accept:
			// the instance sends those keys anyway.
			pruned := !tc.wantWeight || !tc.wantHealth
			if extra, _ := schema["additionalProperties"].(bool); pruned && !extra {
				t.Errorf("%s output schema on %s has additionalProperties = %v, want true so the fields it stopped advertising still validate", id, tc.tier, schema["additionalProperties"])
			}
			// Input pruning is the strict one: a lower-tier client must not
			// be invited to send a parameter its instance rejects, so the
			// input schema is not loosened the way the output schema is.
			if extra, _ := actionInputSchema(t, catalogs[tc.tier], id)["additionalProperties"].(bool); extra {
				t.Errorf("%s input schema on %s has additionalProperties = true, want input pruning to stay strict", id, tc.tier)
			}
		})
	}
	// One process, three tiers, one reflected base: the Ultimate catalog must
	// still carry what the Free build pruned, and no two tiers may be reading
	// the same output map.
	free := actionOutputSchema(t, catalogs[edition.Free], id)
	ultimate := actionOutputSchema(t, catalogs[edition.Ultimate], id)
	if fmt.Sprintf("%p", free) == fmt.Sprintf("%p", ultimate) {
		t.Fatal("the Free and Ultimate output schemas are one map, so one tier's pruning is the other's schema")
	}
	if _, has := ultimate["properties"].(map[string]any)["health_status"]; !has {
		t.Error("the Ultimate output schema lost health_status, so a lower tier's pruning reached the shared base")
	}
}

// TestActionCatalog_KeysEveryEnterpriseBuildSends_AreAdvertisedWithoutALicense
// verifies that a key GitLab's entity sends from ee/ without asking for a
// license is in the output schema of an Enterprise Edition that has none, and
// in none of a Community Edition instance. The key both builds send shows that
// the row reads the object the action answers.
func TestActionCatalog_KeysEveryEnterpriseBuildSends_AreAdvertisedWithoutALicense(t *testing.T) {
	enterprise := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	community := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity, IncludeMCP: true})
	approvalState := []string{
		"id", "iid", "project_id", "title", "description", "state", "created_at", "updated_at", "merge_status",
		"approvals_required", "approvals_left", "require_password_to_approve", "suggested_approvers", "approvers", "approver_groups",
		"approval_rules_left", "has_approval_rules", "merge_request_approvers_available", "multiple_approval_rules_available", "invalid_approvers_rules",
	}
	for _, tc := range []struct {
		id     actioncatalog.ActionID
		both   string
		fields []string
	}{
		{"group.get", "full_path", []string{
			"ldap_cn", "ldap_access", "ldap_group_links", "saml_group_links", "wiki_access_level", "duo_namespace_access_rules", "membership_lock",
			"shared_runners_minutes_limit", "extra_shared_runners_minutes_limit", "prevent_forking_outside_group", "service_access_tokens_expiration_enforced",
		}},
		{"access.approve_group", "username", []string{"membership_state", "email"}},
		{"access.approve_project", "username", []string{"membership_state", "email"}},
		{"admin.cluster_agent_get", "name", []string{"is_receptive"}},
		{"branch.get_protected", "push_access_levels", []string{"unprotect_access_levels", "code_owner_approval_required", "inherited"}},
		{"environment.deployment_get", "iid", []string{"approvals", "approval_summary", "pending_approval_count"}},
		{"group.group_board_get", "hide_backlog_list", []string{"group"}},
		{"group.group_member_get", "username", []string{"membership_state", "is_using_seat", "email"}},
		{"issue.get", "iid", []string{"blocking_issues_count"}},
		{"merge_request.approval_config", "user_can_approve", approvalState},
		{"merge_request.approve", "user_can_approve", approvalState},
		{"merge_request.unapprove", "user_can_approve", approvalState},
		{"project.board_get", "hide_backlog_list", []string{"group"}},
		{"project.get", "path_with_namespace", []string{
			"compliance_frameworks", "requirements_enabled", "requirements_access_level", "security_and_compliance_enabled",
			"auto_duo_code_review_enabled", "ai_governance_enabled",
		}},
		{"project.member_get", "username", []string{"membership_state", "is_using_seat", "email"}},
		{"project.mirror_get", "url", []string{"mirror_branch_regex"}},
		{"snippet.get", "raw_url", []string{"repository_storage"}},
		{"user.get", "username", []string{"using_license_seat", "scim_identities", "shared_runners_minutes_limit", "extra_shared_runners_minutes_limit"}},
		{"user.namespace_get", "full_path", []string{
			"billable_members_count", "plan", "trial", "trial_ends_on", "seats_in_use", "max_seats_used", "max_seats_used_changed_at", "end_date", "ci_minutes_usage",
		}},
	} {
		t.Run(string(tc.id), func(t *testing.T) {
			licensed, _ := actionOutputSchema(t, enterprise, tc.id)["properties"].(map[string]any)
			without, _ := actionOutputSchema(t, community, tc.id)["properties"].(map[string]any)
			if _, has := without[tc.both]; !has {
				t.Fatalf("%s advertises no %s on Community Edition", tc.id, tc.both)
			}
			for _, field := range tc.fields {
				if _, has := licensed[field]; !has {
					t.Errorf("%s advertises no %s on an Enterprise Edition without a license, which sends it", tc.id, field)
				}
				if _, has := without[field]; has {
					t.Errorf("%s advertises %s on Community Edition, which has no such key", tc.id, field)
				}
			}
		})
	}
}

// TestActionCatalog_KeysOfAnotherInstance_AreTaggedAtEveryDepth verifies that a
// key GitLab's ee/ entities send carries the need GitLab's code asks for before
// it sends the key, below the root too, since the tag decides which output
// schemas leave the key out. A need other than the build is read on an
// Enterprise Edition without a license, which is the instance that must not be
// told it gets the key.
func TestActionCatalog_KeysOfAnotherInstance_AreTaggedAtEveryDepth(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, Build: edition.BuildEnterprise, IncludeMCP: true})
	const enterprise, dotCom, premium, ultimate = toolutil.NeedsEnterpriseBuild, toolutil.NeedsGitLabDotCom, "premium", "ultimate"
	for _, tc := range []struct {
		id     actioncatalog.ActionID
		needs  string
		fields []string
	}{
		{"admin.cluster_agent_list", enterprise, []string{"agents[].is_receptive"}},
		{"admin.namespace_update", dotCom, []string{
			"shared_runners_minutes_limit", "extra_shared_runners_minutes_limit", "additional_purchased_storage_size", "additional_purchased_storage_ends_on",
		}},
		{"branch.get_protected", ultimate, []string{"push_access_levels[].member_role_id", "push_access_levels[].member_role_name"}},
		{"branch.get_protected", enterprise, []string{"push_access_levels[].user_id", "push_access_levels[].group_id"}},
		{"environment.get", enterprise, []string{"cluster_agent.is_receptive"}},
		{"group.get", dotCom, []string{"web_based_commit_signing_enabled"}},
		{"group.get", ultimate, []string{"shared_with_groups[].member_role_id", "ldap_group_links[].member_role_id", "saml_group_links[].member_role_id"}},
		{"group.group_board_list", enterprise, []string{"boards[].group"}},
		{"group.members", enterprise, []string{"members[].membership_state", "members[].is_using_seat", "members[].email"}},
		{"group.members", premium, []string{"members[].group_saml_identity", "members[].group_scim_identity", "members[].override"}},
		{"group.members", ultimate, []string{"members[].member_role"}},
		{"issue.link_get", enterprise, []string{"source_issue.blocking_issues_count"}},
		{"issue.link_list", enterprise, []string{"relations[].blocking_issues_count"}},
		{"issue.work_item_closing_mr_list", premium, []string{"closing_merge_requests[].merge_request.approvals_before_merge"}},
		{"project.board_list", enterprise, []string{"boards[].group"}},
		{"project.get", dotCom, []string{"web_based_commit_signing_enabled"}},
		{"project.get", ultimate, []string{"secret_push_protection_enabled", "pre_receive_secret_detection_enabled"}},
		{"project.integration_get", enterprise, []string{"integration.vulnerability_events"}},
		{"project.members", enterprise, []string{"members[].membership_state", "members[].is_using_seat", "members[].email"}},
		{"tag.get_protected", enterprise, []string{"create_access_levels[].user_id", "create_access_levels[].group_id"}},
		{"user.get", enterprise, []string{"identities[].saml_provider_id"}},
		{"user.key_get_with_user", enterprise, []string{
			"user.scim_identities", "user.identities[].saml_provider_id", "user.shared_runners_minutes_limit", "user.extra_shared_runners_minutes_limit",
		}},
		{"user.namespace_get", dotCom, []string{
			"shared_runners_minutes_limit", "extra_shared_runners_minutes_limit", "additional_purchased_storage_size", "additional_purchased_storage_ends_on",
		}},
		{"user.todo_list", premium, []string{"todos[].target.approvals_before_merge"}},
	} {
		t.Run(string(tc.id)+"/"+tc.needs, func(t *testing.T) {
			action, ok := catalog.Action(tc.id)
			if !ok {
				t.Fatalf("%s missing from catalog", tc.id)
			}
			build := edition.BuildEnterprise
			if tc.needs == enterprise {
				build = edition.BuildCommunity
			}
			pruned := toolutil.TierPrunedFields(action.Route.OutputType, edition.Free, build)
			for _, field := range tc.fields {
				if got := pruned[field]; got != tc.needs {
					t.Errorf("%s says its %s needs %q, want %q", tc.id, field, got, tc.needs)
				}
			}
		})
	}
}

// outputLandmarks are keys of an answer that not every instance sends, at the
// root of a schema and in the entries of a list, by whether the schema of
// Community Edition, of an Enterprise Edition without a license, at Premium and
// at Ultimate, and of a Free GitLab.com lists each.
var outputLandmarks = []struct {
	id    actioncatalog.ActionID
	field string
	lists [5]bool
}{
	{"environment.deployment_list", "deployments[].approvals", [5]bool{false, true, true, true, true}},
	{"group.members", "members[].member_role", [5]bool{false, false, false, true, false}},
	{"interactive.issue_create", "epic", [5]bool{false, false, true, true, false}},
	{"interactive.issue_create", "health_status", [5]bool{false, false, false, true, false}},
	{"interactive.mr_create", "approvals_before_merge", [5]bool{false, false, true, true, false}},
	{"interactive.project_create", "compliance_frameworks", [5]bool{false, true, true, true, true}},
	{"interactive.project_create", "path_with_namespace", [5]bool{true, true, true, true, true}},
	{"project.members", "members[].email", [5]bool{false, true, true, true, true}},
	{"project.members", "members[].is_using_seat", [5]bool{false, true, true, true, true}},
	{"project.members", "members[].username", [5]bool{true, true, true, true, true}},
	{"user.namespace_list", "namespaces[].additional_purchased_storage_size", [5]bool{false, false, false, false, true}},
}

// TestActionCatalog_OutputSchemas_LeaveOutWhatTheInstanceDoesNotSend walks
// every action an instance is served, the standalone ones with them, and holds
// its output schema to the type it describes at every depth: a field whose tag
// needs another tier or another build is not in it, and the object it was taken
// from accepts a key it does not list, since GitLab may send the field all the
// same and the server must not refuse its own answer. [outputLandmarks] says
// what that comes to for keys a reader looks for.
func TestActionCatalog_OutputSchemas_LeaveOutWhatTheInstanceDoesNotSend(t *testing.T) {
	for i, instance := range []struct {
		name   string
		client *gitlabclient.Client
		tier   edition.Tier
		build  edition.Build
	}{
		{"Community Edition", nil, edition.Free, edition.BuildCommunity},
		{"Enterprise Edition without a license", nil, edition.Free, edition.BuildEnterprise},
		{"Premium", nil, edition.Premium, edition.BuildEnterprise},
		{"Ultimate", nil, edition.Ultimate, edition.BuildEnterprise},
		{"GitLab.com Free", newGitLabDotComClient(t), edition.Free, edition.BuildGitLabDotCom},
	} {
		t.Run(instance.name, func(t *testing.T) {
			catalog, err := dynamictools.AddStandaloneCatalog(
				mustBuildActionCatalog(t, instance.client, ActionCatalogOptions{Tier: instance.tier, Build: instance.build, IncludeMCP: true}),
				instance.client,
				dynamictools.StandaloneOptions{Specs: StandaloneSurfaceToolSpecsFor(instance.client, instance.tier, instance.build)},
			)
			if err != nil {
				t.Fatalf("AddStandaloneCatalog() error = %v", err)
			}
			for _, action := range catalog.Actions() {
				for field, needs := range toolutil.TierPrunedFields(action.Route.OutputType, instance.tier, instance.build) {
					assertOutputFieldLeftOut(t, action, field, needs)
				}
			}
			for _, landmark := range outputLandmarks {
				if _, lists := schemaPropertyAt(actionOutputSchema(t, catalog, landmark.id), landmark.field); lists != landmark.lists[i] {
					t.Errorf("%s lists %s = %t, want %t", landmark.id, landmark.field, lists, landmark.lists[i])
				}
			}
		})
	}
}

// assertOutputFieldLeftOut holds the output schema of action to not listing
// field, a path into it, and the object that would hold the field to accepting
// a key it does not list.
func assertOutputFieldLeftOut(t *testing.T, action actioncatalog.Action, field, needs string) {
	t.Helper()
	schema := action.Route.OutputSchema
	if _, lists := schemaPropertyAt(schema, field); lists {
		t.Errorf("%s lists %s, which needs %s", action.ID, field, needs)
	}
	if holderPath, _, nested := strings.CutLast(field, "."); nested {
		holder, _ := schemaPropertyAt(schema, holderPath)
		schema = entrySchema(holder)
	}
	if open, _ := schema["additionalProperties"].(bool); !open {
		t.Errorf("%s refuses an answer that carries %s, which its schema leaves out", action.ID, field)
	}
}

// TestCentralTierFilter_SearchCodeContextBound_SurvivesEveryTier verifies that
// the bound the code search input publishes for num_context_lines, the 0 to 20
// GitLab Enterprise accepts, reaches the catalog every surface projects from,
// at each tier: an Enterprise Edition without a license may have the advanced
// search that honors it. The input schema is pruned per tier, and a pruning that
// rebuilt the property would lose the bound: a client would then send 21,
// which the handler refuses only once it is called and the individual tool's
// schema no longer refuses at all.
func TestCentralTierFilter_SearchCodeContextBound_SurvivesEveryTier(t *testing.T) {
	const id = actioncatalog.ActionID("search.code")
	assertInputsOfferedFrom(t, []tieredInput{
		{name: "num_context_lines", id: id, field: "num_context_lines", from: edition.Free},
		{name: "regex", id: id, field: "regex", from: edition.Premium},
		{name: "search_type", id: id, field: "search_type", from: edition.Free},
	})
	for _, tier := range []edition.Tier{edition.Free, edition.Premium, edition.Ultimate} {
		t.Run(tier.String(), func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
			properties, _ := actionInputSchema(t, catalog, id)["properties"].(map[string]any)
			contextLines, _ := properties["num_context_lines"].(map[string]any)
			if contextLines["minimum"] != float64(0) || contextLines["maximum"] != float64(20) {
				t.Errorf("%s publishes num_context_lines as %v on %s, want minimum 0 and maximum 20", id, contextLines, tier)
			}
		})
	}
}

// actionOutputSchema returns the named action's output schema from a catalog.
func actionOutputSchema(t *testing.T, catalog *actioncatalog.Catalog, id actioncatalog.ActionID) map[string]any {
	t.Helper()
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("%s missing from catalog", id)
	}
	if action.Route.OutputSchema == nil {
		t.Fatalf("%s has no output schema", id)
	}
	return action.Route.OutputSchema
}

// actionInputSchema returns the named action's input schema from a catalog.
func actionInputSchema(t *testing.T, catalog *actioncatalog.Catalog, id actioncatalog.ActionID) map[string]any {
	t.Helper()
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("%s missing from catalog", id)
	}
	return action.Route.InputSchema
}

// assertLandmarkTiers checks one landmark action against the three tier
// catalogs: present on Free and Premium exactly as declared, always on Ultimate.
func assertLandmarkTiers(t *testing.T, free, premium, ultimate *actioncatalog.Catalog, id actioncatalog.ActionID, freeOK, premiumOK bool) {
	t.Helper()
	if _, ok := free.Action(id); ok != freeOK {
		t.Errorf("Free: action %s present=%v, want %v", id, ok, freeOK)
	}
	if _, ok := premium.Action(id); ok != premiumOK {
		t.Errorf("Premium: action %s present=%v, want %v", id, ok, premiumOK)
	}
	if _, ok := ultimate.Action(id); !ok {
		t.Errorf("Ultimate: action %s must be present", id)
	}
}

// issueCreateHasInputProp reports whether the issue.create action's input schema
// in the catalog advertises the named property.
func issueCreateHasInputProp(t *testing.T, catalog *actioncatalog.Catalog, prop string) bool {
	t.Helper()
	return actionHasInputProp(t, catalog, "issue.create", prop)
}

// actionHasInputProp reports whether the named action's input schema in the
// catalog advertises the named property.
func actionHasInputProp(t *testing.T, catalog *actioncatalog.Catalog, id actioncatalog.ActionID, prop string) bool {
	t.Helper()
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("%s missing from catalog", id)
	}
	_, has := schemaPropertyAt(action.Route.InputSchema, prop)
	return has
}

// TestActionSpecCoverage_AllCatalogRoutesClassified verifies ActionSpecCoverage when all catalog routes classified.
func TestActionSpecCoverage_AllCatalogRoutesClassified(t *testing.T) {
	catalog := mustBuildDynamicActionCatalogForTest(t, newGitLabDotComClient(t), true)
	missing := make([]actioncatalog.ActionID, 0)
	for _, action := range catalog.Actions() {
		if action.SpecBacked {
			continue
		}
		missing = append(missing, action.ID)
	}
	if len(missing) > 0 {
		t.Fatalf("catalog actions must be spec-backed:\n%s", formatMissingActionSpecs(missing))
	}
}

// TestTable_CoversTheCatalog holds the generated fine-grained table to the
// catalog this tree builds, in both directions: every action of the Ultimate
// catalog, on a self-managed instance and on GitLab.com with the standalone
// actions, carries the row the catalog read for it, and every row names an
// action one of them holds. A new action without a row is served to a
// fine-grained session with no requirement at all, and a row whose action is
// gone answers for nothing; both mean make gen-action-grants was not run.
func TestTable_CoversTheCatalog(t *testing.T) {
	freshness.SkipIfDeferred(t)
	built := map[string]bool{}
	instances := []struct {
		name   string
		client *gitlabclient.Client
	}{{name: "self-managed"}, {name: "GitLab.com", client: newGitLabDotComClient(t)}}
	for _, instance := range instances {
		t.Run(instance.name, func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, instance.client, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
			catalog, err := dynamictools.AddStandaloneCatalog(catalog, instance.client, dynamictools.StandaloneOptions{})
			if err != nil {
				t.Fatalf("AddStandaloneCatalog() error = %v", err)
			}
			for _, action := range catalog.Actions() {
				built[string(action.ID)] = true
				if action.FineGrained == nil || action.FineGrained != actiongrants.Requirement(string(action.ID)) {
					t.Errorf("%s carries no fine-grained row; run make gen-action-grants", action.ID)
				}
			}
		})
	}
	for _, row := range actiongrants.Table().Actions {
		if !built[row.ID] {
			t.Errorf("the fine-grained table has a row for %s, which no catalog builds; run make gen-action-grants", row.ID)
		}
	}
}

// TestTable_IncludedParts_AreNamesTheActionTakes holds the include name the
// generated table marks a part of an answer with to the enum of the action's
// own include input. The name is read back from the document's flag, and one
// the action does not take would leave the part out of every note: no call
// could have asked for it.
func TestTable_IncludedParts_AreNamesTheActionTakes(t *testing.T) {
	freshness.SkipIfDeferred(t)
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	table := actiongrants.Table()
	marked := 0
	for _, action := range catalog.Actions() {
		if action.FineGrained == nil || action.FineGrained.Denied != nil {
			continue
		}
		for _, part := range table.Describe(action.FineGrained).EmptyWhenIncluded {
			marked++
			properties, _ := action.Route.InputSchema["properties"].(map[string]any)
			include, _ := properties[toolutil.GraphQLIncludeParam].(map[string]any)
			items, _ := include["items"].(map[string]any)
			names, _ := items["enum"].([]any)
			if !slices.Contains(names, any(part.Include)) {
				t.Errorf("%s: %s is marked with include %q, which its include input does not take: %v", action.ID, part.Selection, part.Include, names)
			}
		}
	}
	if marked == 0 {
		t.Error("the fine-grained table marks no part with an include, and the vulnerability reads have some; run make gen-action-grants")
	}
}

// TestBuildActionCatalog_EveryAction_ResolvesToListDetailOrMutate holds the
// content kind of every action the server can serve to what the action does
// (issue 1168): the Ultimate catalog on a self-managed instance and on
// GitLab.com, with the MCP group and the standalone actions, since those are
// every action any tier of either serves. Each resolves to list, detail or
// mutate, never the assistant default it fell back to while only five
// packages declared a kind; the action and the route the dispatchers annotate
// from carry the same one; a write is a mutation; no read is; a read whose
// output is a collection envelope is a list; and so is a read that takes a page
// and publishes one list of objects, whatever sits beside it.
//
// A new action therefore cannot reach a client annotated as nothing in
// particular, and an override that called a write a detail, or a page of rows
// something else, fails here rather than being served. The last rule is the
// one the derivation cannot apply itself: a page of a list published beside
// an echo of its scope reads as one object to the shape, and the input that
// takes a page is what says it is not, so such an action fails here until it
// declares the list override.
func TestBuildActionCatalog_EveryAction_ResolvesToListDetailOrMutate(t *testing.T) {
	instances := []struct {
		name   string
		client *gitlabclient.Client
	}{{name: "self-managed", client: UnboundClient(false)}, {name: "GitLab.com", client: UnboundClient(true)}}
	for _, instance := range instances {
		t.Run(instance.name, func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, instance.client, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
			catalog, err := dynamictools.AddStandaloneCatalog(catalog, instance.client, dynamictools.StandaloneOptions{})
			if err != nil {
				t.Fatalf("AddStandaloneCatalog() error = %v", err)
			}
			counts := map[string]int{}
			for _, action := range catalog.Actions() {
				if problem := contentKindProblem(action); problem != "" {
					t.Errorf("%s: %s", action.ID, problem)
					continue
				}
				counts[action.Route.ContentKind]++
			}
			for _, kind := range []string{toolutil.ActionSpecContentList, toolutil.ActionSpecContentDetail, toolutil.ActionSpecContentMutate} {
				if counts[kind] == 0 {
					t.Errorf("no action resolves to %s, so the rule for it was never exercised", kind)
				}
			}
			t.Logf("%d actions: %d list, %d detail, %d mutate", catalog.CountActions(),
				counts[toolutil.ActionSpecContentList], counts[toolutil.ActionSpecContentDetail], counts[toolutil.ActionSpecContentMutate])
		})
	}
}

// contentKindProblem says what is wrong with an action's resolved content
// kind, or nothing when it is the one its behavior calls for.
func contentKindProblem(action actioncatalog.Action) string {
	kind := action.Route.ContentKind
	switch {
	case kind != toolutil.ActionSpecContentList && kind != toolutil.ActionSpecContentDetail && kind != toolutil.ActionSpecContentMutate:
		return fmt.Sprintf("resolves to content kind %q, want list, detail or mutate", kind)
	case action.ContentKind != kind:
		return fmt.Sprintf("the action carries content kind %q and its route %q, want one value", action.ContentKind, kind)
	case !action.ReadOnly && kind != toolutil.ActionSpecContentMutate:
		return fmt.Sprintf("is a write annotated as %s, want mutate", kind)
	case action.ReadOnly && kind == toolutil.ActionSpecContentMutate:
		return "is a read annotated as a mutation"
	case action.ReadOnly && toolutil.CollectionShapeOf(action.Route.OutputType).IsCollection() && kind != toolutil.ActionSpecContentList:
		return fmt.Sprintf("reads a collection envelope and is annotated as %s, want list", kind)
	case action.ReadOnly && takesAPage(action.Route) && publishedObjectLists(action.Route.OutputType) == 1 && kind != toolutil.ActionSpecContentList:
		return fmt.Sprintf("takes a page and publishes one list of objects, and is annotated as %s; declare the list override", kind)
	}
	return ""
}

// takesAPage reports whether a route's input schema accepts a page number,
// which every paginated GitLab list takes through toolutil.PaginationInput.
func takesAPage(route toolutil.ActionRoute) bool {
	properties, _ := route.InputSchema["properties"].(map[string]any)
	_, ok := properties["page"]
	return ok
}

// publishedObjectLists counts the lists of objects an output type publishes,
// following the untagged embeds whose fields encoding/json promotes. A read of
// one object that carries several lists, such as a group with its projects
// and its shared projects, is not a page of any one of them, so only a single
// list is read as the page the input asks for.
func publishedObjectLists(outputType reflect.Type) int {
	if outputType == nil || derefType(outputType).Kind() != reflect.Struct {
		return 0
	}
	outputType = derefType(outputType)
	lists := 0
	for field := range outputType.Fields() {
		fieldType := derefType(field.Type)
		switch {
		case field.Anonymous && fieldType.Kind() == reflect.Struct && field.Tag.Get("json") == "":
			lists += publishedObjectLists(fieldType)
		case !field.IsExported() || field.Tag.Get("json") == "-":
		case fieldType.Kind() == reflect.Slice && derefType(fieldType.Elem()).Kind() == reflect.Struct:
			lists++
		}
	}
	return lists
}

// derefType follows pointers to the type underneath.
func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// TestBuildActionCatalog_OffsetLists_ClaimNoKeysetPagination verifies that no
// list GitLab pages by offset alone tells a caller it can be paged by keyset
// (issue 1165). Such a list takes page and offers no page_token, since R-PAGE
// fails the audit on one that offers it, and its usage line, its individual
// tool description, its parameter descriptions and its parameter guidance
// say nothing of keyset pagination but to deny it: a model that read "offset
// or keyset pagination" asked for pagination=keyset, which GitLab ignores or
// refuses there. A list that does page by keyset offers page_token and is not
// judged, and a GraphQL list takes no page.
func TestBuildActionCatalog_OffsetLists_ClaimNoKeysetPagination(t *testing.T) {
	instances := []struct {
		name   string
		client *gitlabclient.Client
	}{{name: "self-managed", client: UnboundClient(false)}, {name: "GitLab.com", client: UnboundClient(true)}}
	for _, instance := range instances {
		t.Run(instance.name, func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, instance.client, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
			judged := 0
			for _, action := range catalog.Actions() {
				properties, _ := action.Route.InputSchema["properties"].(map[string]any)
				_, page := properties["page"]
				_, pageToken := properties["page_token"]
				if !page || pageToken {
					continue
				}
				judged++
				for _, claim := range keysetClaims(action) {
					t.Errorf("%s pages by offset alone, and its %s", action.ID, claim)
				}
			}
			if judged == 0 {
				t.Error("no action takes page without page_token, so the rule was never exercised")
			}
		})
	}
}

// keysetClaims lists the served texts of an action that offer keyset
// pagination, each named by where it is served.
func keysetClaims(action actioncatalog.Action) []string {
	texts := map[string]string{"usage line": action.Usage, "individual description": action.IndividualTool.Description}
	properties, _ := action.Route.InputSchema["properties"].(map[string]any)
	for name, property := range properties {
		if schema, ok := property.(map[string]any); ok {
			description, _ := schema["description"].(string)
			texts["description of "+name] = description
		}
	}
	for name, guidance := range action.Route.ParameterGuidance {
		texts["guidance of "+name] = strings.Join(append([]string{guidance.ValueSource}, guidance.CommonConfusions...), ". ")
	}
	var claims []string
	for _, where := range slices.Sorted(maps.Keys(texts)) {
		for sentence := range strings.SplitSeq(texts[where], ". ") {
			if claimsKeyset(sentence) {
				claims = append(claims, fmt.Sprintf("%s says %q", where, sentence))
			}
		}
	}
	return claims
}

// claimsKeyset reports whether a sentence offers keyset pagination: it names
// keyset and does not deny it, as "GitLab does not page this list by keyset"
// and "GitLab offers no ordering or keyset pagination on this list" do.
func claimsKeyset(sentence string) bool {
	lower := strings.ToLower(sentence)
	if !strings.Contains(lower, "keyset") {
		return false
	}
	for _, denial := range []string{"no ", "not ", "never "} {
		if strings.Contains(lower, denial) {
			return false
		}
	}
	return true
}

// mustBuildDynamicActionCatalogForTest builds dynamic action catalog for test test fixtures and fails the test on error.
func mustBuildDynamicActionCatalogForTest(t *testing.T, client *gitlabclient.Client, enterprise bool) *actioncatalog.Catalog {
	t.Helper()
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Enterprise: enterprise, IncludeMCP: true})
	catalog, err := dynamictools.AddStandaloneCatalog(catalog, client, dynamictools.StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog() error = %v", err)
	}
	return catalog
}

// formatMissingActionSpecs renders the result as a formatted string.
func formatMissingActionSpecs(ids []actioncatalog.ActionID) string {
	var builder strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&builder, "\t%s\n", id)
	}
	return builder.String()
}

// BenchmarkBuildActionCatalog_Ultimate measures the cost of building the full
// Ultimate action catalog, which HTTP mode pays once per catalog configuration
// rather than per credential (see shared_catalog.go).
func BenchmarkBuildActionCatalog_Ultimate(b *testing.B) {
	client := benchClient(b)
	b.ResetTimer()
	for range b.N {
		if _, err := BuildActionCatalog(client, ActionCatalogOptions{Enterprise: true, IncludeMCP: true}); err != nil {
			b.Fatal(err)
		}
	}
}

// TestActionAnnotations_AdditiveActionsAreNotIdempotent is the gate for a hint
// that can only mislead when it is wrong.
//
// idempotentHint tells a model that repeating a call has no further effect.
// Nothing enforces it, so its entire purpose is to say whether a retry is safe,
// which makes an inaccurate one worse than an absent one.
//
// Logging spent time was the case that was wrong. GitLab's add_spent_time is
// additive — two calls of "1h" leave two hours — and the action was built
// through the update helper, which marks everything idempotent. A model
// retrying a call whose result it could not observe would have doubled a
// timesheet entry, quietly and in a place nobody checks for a while.
//
// The rule is checked by name because the name is the claim: an action called
// "add" that also says repeating it changes nothing is either misnamed or
// mis-annotated, and either way it should be looked at. Actions that genuinely
// set a value are named for it — set, update, reset — and keep the hint.
func TestActionAnnotations_AdditiveActionsAreNotIdempotent(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true})

	var checked int
	for _, action := range catalog.Actions() {
		name := string(action.ID)
		short := name
		if _, after, found := strings.CutLast(name, "."); found {
			short = after
		}
		if !strings.HasPrefix(short, "add_") && !strings.HasSuffix(short, "_add") && short != "add" {
			continue
		}
		checked++

		if action.Idempotent {
			t.Errorf("%s is annotated idempotent while its name says it accumulates; "+
				"a model may retry it and apply the effect twice", name)
		}
	}

	if checked == 0 {
		t.Fatal("no additive action was found, so this gate asserted nothing")
	}
	t.Logf("checked %d additive action(s)", checked)
}

// TestActionAnnotations_UpdatesThatAccumulate_AreNotIdempotent holds the same
// hint to what an action takes, since an update that sets most of its fields
// can still add through one of them and its name does not say so. The hint
// covers every call of the action, so one input that logs time again or
// flips a reaction back is enough to make it false.
func TestActionAnnotations_UpdatesThatAccumulate_AreNotIdempotent(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate})

	accumulating := map[string]int{}
	for _, action := range catalog.Actions() {
		if action.ReadOnly {
			continue
		}
		properties, _ := action.Route.InputSchema["properties"].(map[string]any)
		for name, property := range properties {
			if name != "timelog" && !offersToggle(property) {
				continue
			}
			accumulating[name]++
			if action.Idempotent {
				t.Errorf("%s is annotated idempotent and takes %s, which a repeated call applies again", action.ID, name)
			}
		}
	}
	for _, name := range []string{"timelog", "award_emoji"} {
		t.Run(name, func(t *testing.T) {
			if accumulating[name] == 0 {
				t.Errorf("no action takes %s, so the rule was not exercised on it", name)
			}
		})
	}
}

// offersToggle reports whether an input schema, or one of an object's own
// properties, takes TOGGLE, which GitLab answers by undoing the call before.
func offersToggle(schema any) bool {
	property, _ := schema.(map[string]any)
	values, _ := property["enum"].([]any)
	if slices.Contains(values, any("TOGGLE")) {
		return true
	}
	fields, _ := property["properties"].(map[string]any)
	return slices.ContainsFunc(slices.Collect(maps.Values(fields)), offersToggle)
}

// Shared catalog memoization for this package's tests: building the full
// catalog resolves and validates ~850 action schemas (~2s), and the result
// depends only on the projection options, so tests share one build per
// option set.

// TestBuildActionCatalog_ReturnsABoundCopyOfTheSharedCatalog verifies the
// public builder hands every caller its own catalog bound from one shared
// origin, and that a call carrying spec-group overrides, which the cache
// cannot key, builds a private catalog with no origin.
func TestBuildActionCatalog_ReturnsABoundCopyOfTheSharedCatalog(t *testing.T) {
	first, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog(first) error = %v", err)
	}
	second, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("BuildActionCatalog(second) error = %v", err)
	}
	if first == second || first.SharedOrigin() == nil || first.SharedOrigin() != second.SharedOrigin() {
		t.Fatal("two calls did not return distinct catalogs bound from one shared origin")
	}
	if first.SharedOrigin() == first {
		t.Fatal("BuildActionCatalog() handed out the shared origin itself, want a bound copy")
	}

	overridden, err := BuildActionCatalog(nil, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, SpecGroups: []ActionSpecGroup{{
		ToolName:     "gitlab_test_override",
		OwnerPackage: "tests",
		Actions:      []toolutil.ActionSpec{toolutil.NewReadActionSpec("list", toolutil.RouteAction(nil, testListAction), toolutil.ActionSpecOptions{OwnerPackage: "tests"})},
	}}})
	if err != nil {
		t.Fatalf("BuildActionCatalog(overrides) error = %v", err)
	}
	if overridden.SharedOrigin() != nil {
		t.Fatal("a catalog built with spec-group overrides reported a shared origin")
	}
}

// testListAction is a typed handler for catalogs built with overrides.
func testListAction(context.Context, *gitlabclient.Client, struct{}) (struct{}, error) {
	return struct{}{}, nil
}

// sharedCatalogKey identifies one cacheable nil-client catalog projection.
type sharedCatalogKey struct {
	tier       edition.Tier
	build      edition.Build
	enterprise bool
	includeMCP bool
}

var (
	testCatalogsMu sync.Mutex
	testCatalogs   = map[sharedCatalogKey]*actioncatalog.Catalog{}
)

// cacheableCatalogOptions reports whether opts only carries the fields the
// shared cache keys on: a client or spec-group override makes the
// build unique to its caller.
func cacheableCatalogOptions(opts ActionCatalogOptions) bool {
	return opts.SpecGroups == nil
}

// sharedActionCatalog returns a clone of the memoized nil-client catalog for
// opts, building it on first use.
func sharedActionCatalog(opts ActionCatalogOptions) (*actioncatalog.Catalog, error) {
	key := sharedCatalogKey{tier: opts.Tier, build: opts.Build, enterprise: opts.Enterprise, includeMCP: opts.IncludeMCP}
	testCatalogsMu.Lock()
	defer testCatalogsMu.Unlock()
	if cached, ok := testCatalogs[key]; ok {
		return cached.Clone(), nil
	}
	catalog, err := BuildActionCatalog(nil, opts)
	if err != nil {
		return nil, err
	}
	testCatalogs[key] = catalog
	return catalog.Clone(), nil
}

// Guard for the tool-name references embedded in the catalog's free-text
// surfaces: usage sentences, descriptions, aliases, and parameter guidance
// name other tools, and every such name must resolve on the surface that
// serves it.

// textNameToken matches anything that looks like a tool reference inside
// free text.
var textNameToken = regexp.MustCompile(`\bgitlab_[a-z0-9_]+\b`)

// textNameAllowlist holds gitlab_-prefixed tokens that are GitLab API
// vocabulary, not tool references: template-type enum values in the
// project templates schemas.
var textNameAllowlist = map[string]bool{
	"gitlab_ci_ymls":        true,
	"gitlab_ci_syntax_ymls": true,
}

// TestCatalogTextFields_NameReferencesResolve verifies every tool-name
// token in the catalog's text fields resolves against the catalog itself.
// The sweep that introduced this guard found a ghost alias and two
// archive descriptions whose "(read-only)" parenthetical described the
// archived project, not the action.
func TestCatalogTextFields_NameReferencesResolve(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	valid := map[string]bool{
		"gitlab_find_action":    true,
		"gitlab_execute_action": true,
	}
	for _, spec := range StandaloneSurfaceToolSpecs(nil) {
		if action, err := spec.ActionSpec(); err == nil {
			valid[action.IndividualTool.Name] = true
		}
	}
	// The catalog is the second source: it carries every action projected onto
	// the individual and meta surfaces, which the domain specs above do not.
	for _, action := range catalog.Actions() {
		if action.IndividualTool.Name != "" {
			valid[action.IndividualTool.Name] = true
		}
		if action.ToolName != "" {
			valid[action.ToolName] = true
		}
	}

	check := func(owner, field, text string) {
		t.Helper()
		for _, token := range textNameToken.FindAllString(text, -1) {
			if !valid[token] && !textNameAllowlist[token] {
				t.Errorf("%s (%s) references %q, which is not a tool or dispatcher in the catalog", owner, field, token)
			}
		}
	}
	for _, action := range catalog.Actions() {
		id := string(action.ID)
		check(id, "usage", action.Usage)
		check(id, "description", action.IndividualTool.Description)
		for _, alias := range action.Aliases {
			check(id, "alias", alias)
		}
		for param, guidance := range action.Route.ParameterGuidance {
			check(id, "guidance."+param, strings.Join(append([]string{guidance.ValueSource, guidance.ExampleBinding}, guidance.CommonConfusions...), " "))
		}
	}
}

// TestBuildActionCatalog_ExclusionByIndividualToolNameHoldsOnTheRealCatalog
// verifies action-level exclusion against the production catalog rather than a
// two-action fixture.
//
// Removing one action rebuilds its group and re-validates it, and the real
// groups carry schema URIs, aliases and compatibility aliases that a fixture
// does not. The surviving catalog must still validate, must still resolve its
// other actions, and must not have lost the group the excluded action lived in
// — a dispatcher losing 40 read actions because one write action was named
// would be a worse outcome than the silent no-op this replaced.
func TestBuildActionCatalog_ExclusionByIndividualToolNameHoldsOnTheRealCatalog(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	tests := []struct {
		name    string
		exclude string
		goneID  actioncatalog.ActionID
		keptID  actioncatalog.ActionID
		group   string
	}{
		{
			name:    "individual tool name",
			exclude: "gitlab_issue_delete",
			goneID:  "issue.delete",
			keptID:  "issue.list",
			group:   "gitlab_issue",
		},
		{
			name:    "canonical action ID",
			exclude: "project.get",
			goneID:  "project.get",
			keptID:  "project.list",
			group:   "gitlab_project",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filtered, unmatched := catalog.FilterExcludedToolNames([]string{tt.exclude})
			if len(unmatched) != 0 {
				t.Fatalf("FilterExcludedToolNames(%q) unmatched = %v, want none", tt.exclude, unmatched)
			}
			if err := filtered.Validate(); err != nil {
				t.Fatalf("filtered catalog Validate() error = %v", err)
			}
			if _, ok := filtered.Action(tt.goneID); ok {
				t.Errorf("action %s survived exclusion by %q", tt.goneID, tt.exclude)
			}
			if _, ok := filtered.Action(tt.keptID); !ok {
				t.Errorf("action %s was removed by excluding %q, which does not name it", tt.keptID, tt.exclude)
			}
			if _, ok := filtered.Group(tt.group); !ok {
				t.Errorf("group %s disappeared because one of its actions was excluded", tt.group)
			}
			if got, want := filtered.CountActions(), catalog.CountActions()-1; got != want {
				t.Errorf("filtered CountActions() = %d, want %d (exactly one action removed)", got, want)
			}
		})
	}
}

// permission401Route is one served action whose GitLab route refuses a valid
// credential a permission with 401 rather than 403, the site of GitLab's
// source that does it, and the arguments that reach that route.
type permission401Route struct {
	action actioncatalog.ActionID
	site   string // GitLab's file:line at b183f4fad4bd
	params map[string]any
	// hintIsAboutTheToken marks a route whose 401 hint is about the calling
	// token rather than a permission, so it stays after GitLab has said the
	// token itself was refused.
	hintIsAboutTheToken bool
}

// permission401Routes is GitLab's 401 permission refusal as the served
// surface reaches it: every action whose route GitLab answers a permission
// refusal with 401 on, and the site that answers it. The sites that answer so
// and that this server serves no action for (security_scans.rb:54,
// ee/lib/ee/api/helpers.rb:193 and the MLflow helpers) are deliberately
// absent, since a row whose action the catalog does not serve fails.
//
// It is a list kept by hand against GitLab's source, not a discovery gate:
// nothing records which status a GitLab route refuses with, so a new 401 site
// is found by reading GitLab and added here, and the handler behind it gets
// its hint from toolutil.IsPermissionRefusal.
func permission401Routes() []permission401Route {
	project := map[string]any{"project_id": "42"}
	with := func(base, more map[string]any) map[string]any {
		out := make(map[string]any, len(base)+len(more))
		maps.Copy(out, base)
		maps.Copy(out, more)
		return out
	}
	mergeRequest := with(project, map[string]any{"merge_request_iid": 1})
	mirror := with(project, map[string]any{"mirror_id": 7})
	checkOnMR := with(mergeRequest, map[string]any{"check_id": 3})
	samlLink := map[string]any{"group_id": "10", "saml_group_name": "devs"}
	return []permission401Route{
		{action: "merge_request.approve", site: "lib/api/merge_request_approvals.rb:105", params: mergeRequest},
		{action: "merge_request.approval_reset", site: "lib/api/merge_request_approvals.rb:148", params: mergeRequest},
		{action: "merge_request.merge", site: "lib/api/merge_requests.rb:896", params: mergeRequest},
		{action: "merge_request.cancel_auto_merge", site: "lib/api/merge_requests.rb:945", params: mergeRequest},
		{action: "project.mirror_list", site: "lib/api/remote_mirrors.rb:12", params: project},
		{action: "project.mirror_get", site: "lib/api/remote_mirrors.rb:12", params: mirror},
		{action: "project.mirror_get_public_key", site: "lib/api/remote_mirrors.rb:12", params: mirror},
		{action: "project.mirror_add", site: "lib/api/remote_mirrors.rb:12", params: with(project, map[string]any{"url": "https://example.com/repo.git"})},
		{action: "project.mirror_edit", site: "lib/api/remote_mirrors.rb:12", params: mirror},
		{action: "project.mirror_delete", site: "lib/api/remote_mirrors.rb:12", params: mirror},
		{action: "project.mirror_force_push", site: "lib/api/remote_mirrors.rb:12", params: mirror},
		{action: "access.token_project_list", site: "lib/api/resource_access_tokens.rb:32", params: project},
		{action: "access.token_group_list", site: "lib/api/resource_access_tokens.rb:32", params: map[string]any{"group_id": "10"}},
		{action: "access.token_project_get", site: "lib/api/resource_access_tokens.rb:63", params: with(project, map[string]any{"token_id": 3})},
		{action: "access.token_group_get", site: "lib/api/resource_access_tokens.rb:63", params: map[string]any{"group_id": "10", "token_id": 3}},
		{action: "access.token_project_rotate", site: "lib/api/resource_access_tokens.rb:200", params: with(project, map[string]any{"token_id": 3})},
		{action: "access.token_group_rotate", site: "lib/api/resource_access_tokens.rb:200", params: map[string]any{"group_id": "10", "token_id": 3}},
		{action: "access.token_project_rotate_self", site: "lib/api/resource_access_tokens/self_rotation.rb:46", params: project, hintIsAboutTheToken: true},
		{action: "access.token_group_rotate_self", site: "lib/api/resource_access_tokens/self_rotation.rb:46", params: map[string]any{"group_id": "10"}, hintIsAboutTheToken: true},
		{action: "access.token_personal_list", site: "lib/api/helpers/personal_access_tokens_helpers.rb:80", params: map[string]any{"user_id": 5}},
		{action: "access.token_personal_get", site: "lib/api/personal_access_tokens.rb:73", params: map[string]any{"token_id": 3}},
		{action: "access.token_personal_rotate", site: "lib/api/personal_access_tokens.rb:107", params: map[string]any{"token_id": 3}},
		{action: "external_status_check.list_project_checks", site: "ee/lib/api/status_checks.rb:16 and 67", params: project},
		{action: "external_status_check.list_project", site: "ee/lib/api/status_checks.rb:16 and 67", params: project},
		{action: "external_status_check.create_project", site: "ee/lib/api/status_checks.rb:16", params: with(project, map[string]any{"name": "QA", "external_url": "https://qa.example.com"})},
		{action: "external_status_check.update_project", site: "ee/lib/api/status_checks.rb:16, ee/app/services/external_status_checks/update_service.rb:40", params: with(project, map[string]any{"check_id": 3})},
		{action: "external_status_check.delete_project", site: "ee/lib/api/status_checks.rb:16", params: with(project, map[string]any{"check_id": 3})},
		{action: "external_status_check.list_project_mr_checks", site: "ee/lib/api/status_checks.rb:16", params: mergeRequest},
		{action: "external_status_check.retry_project", site: "ee/lib/api/status_checks.rb:16", params: checkOnMR},
		{action: "external_status_check.set_project_mr_status", site: "ee/lib/api/status_checks.rb:16", params: with(mergeRequest, map[string]any{"sha": "abc", "external_status_check_id": 3, "status": "passed"})},
		{action: "project.security_settings_get", site: "ee/lib/api/project_security_settings.rb:30", params: project},
		{action: "project.security_settings_update", site: "ee/lib/api/project_security_settings.rb:53", params: with(project, map[string]any{"secret_push_protection_enabled": true})},
		{action: "group.security_settings_update", site: "ee/lib/api/group_security_settings.rb:36", params: map[string]any{"group_id": "10", "secret_push_protection_enabled": true}},
		{action: "group.saml_link_list", site: "ee/lib/api/saml_group_links.rb:44", params: map[string]any{"group_id": "10"}},
		{action: "group.saml_link_get", site: "ee/lib/api/saml_group_links.rb:112", params: samlLink},
		{action: "group.saml_link_add", site: "ee/lib/api/saml_group_links.rb:75", params: with(samlLink, map[string]any{"access_level": 30})},
		{action: "group.saml_link_delete", site: "ee/lib/api/saml_group_links.rb:139", params: samlLink},
		{action: "issue.emoji_issue_delete", site: "lib/api/award_emoji.rb:124", params: with(project, map[string]any{"issue_iid": 1, "award_id": 2})},
		{action: "issue.emoji_issue_note_delete", site: "lib/api/award_emoji.rb:124", params: with(project, map[string]any{"issue_iid": 1, "note_id": 4, "award_id": 2})},
		{action: "merge_request.emoji_mr_delete", site: "lib/api/award_emoji.rb:124", params: with(mergeRequest, map[string]any{"award_id": 2})},
		{action: "merge_request.emoji_mr_note_delete", site: "lib/api/award_emoji.rb:124", params: with(mergeRequest, map[string]any{"note_id": 4, "award_id": 2})},
		{action: "snippet.emoji_snippet_delete", site: "lib/api/award_emoji.rb:124", params: with(project, map[string]any{"snippet_id": 1, "award_id": 2})},
		{action: "snippet.emoji_snippet_note_delete", site: "lib/api/award_emoji.rb:124", params: with(project, map[string]any{"snippet_id": 1, "note_id": 4, "award_id": 2})},
		{action: "group.update", site: "lib/api/groups.rb:90", params: map[string]any{"group_id": "10", "name": "renamed"}},
		{action: "project.create_fork_relation", site: "lib/api/projects.rb:925", params: with(project, map[string]any{"forked_from_id": 99})},
		{action: "merge_train.add", site: "ee/lib/api/merge_trains.rb:168", params: mergeRequest},
	}
}

// permission401Answer runs route's action in catalog against a GitLab that answers
// every request with status and body, and returns the text of the error the
// action hands a model.
func permission401Answer(t *testing.T, route permission401Route, status int, body string) string {
	t.Helper()
	return refusedActionAnswer(t, route.action, route.params, "", status, body)
}

// refusedActionAnswer runs id's action with params in the Ultimate catalog
// against a GitLab that refuses every request with status and body, and
// returns the text of the error the action hands a model. lookup, when it is
// not empty, is what GitLab answers a GET, for an action that resolves what it
// writes to before the write it is refused.
func refusedActionAnswer(t *testing.T, id actioncatalog.ActionID, params map[string]any, lookup string, status int, body string) string {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lookup != "" && r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, lookup)
			return
		}
		testutil.RespondJSON(w, status, body)
	}))
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate})
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("the Ultimate catalog serves no %s: drop the row or restore the action", id)
	}
	_, err := action.Route.Handler(context.Background(), params)
	if err == nil {
		t.Fatalf("%s answered %d with no error", id, status)
	}
	return err.Error()
}

// TestPermissionRefusedWith401_EveryServedUnauthorizedRoute_CarriesAHint
// ties GitLab's 401 permission refusal to the served surface. Every action whose GitLab route
// refuses a valid credential a permission with 401 is driven through its
// catalog handler against Grape's own refusal body, and must hand the model a
// suggestion: before issue 908, 39 of these 46 carried none, because their
// hints were scoped to the 403 GitLab never sends there.
//
// Driven again with a body GitLab's API guard writes for a revoked token, the
// same actions must carry no suggestion, since the description in front of it
// says the token itself was refused and a permission hint would contradict it.
// Two kinds of row are exempt from that half, on purpose: the self-rotations,
// whose 401 hint is about the calling token and so agrees with that verdict,
// and the group SAML links, which append their hint to every error whatever
// the status and whose wording the licensed end-to-end suite quotes.
func TestPermissionRefusedWith401_EveryServedUnauthorizedRoute_CarriesAHint(t *testing.T) {
	const revokedToken = `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}` //#nosec G101 -- test fixture, not a credential
	for _, route := range permission401Routes() {
		t.Run(string(route.action), func(t *testing.T) {
			refused := permission401Answer(t, route, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
			if !strings.Contains(refused, "Suggestion:") {
				t.Errorf("%s (%s) refused with 401 = %q, want a suggestion naming the permission", route.action, route.site, refused)
			}
			if route.hintIsAboutTheToken {
				return
			}
			rejected := permission401Answer(t, route, http.StatusUnauthorized, revokedToken)
			if strings.Contains(rejected, "Suggestion:") {
				t.Errorf("%s (%s) after a revoked token = %q, want no permission suggestion", route.action, route.site, rejected)
			}
		})
	}
}

// roleHintRoute is one served action whose handler answers a permission
// refusal with the role, the license or the owner the action needs.
type roleHintRoute struct {
	action actioncatalog.ActionID
	params map[string]any
	lookup string // what GitLab answers the read the action makes before its write
	hint   string // a part of the hint only a permission refusal carries
}

// roleHintRoutes are the actions of the domains whose role hints were
// corrected against GitLab's policies for 3.11.0. It is a list kept by hand:
// another handler that names a role belongs here when its hint is keyed on
// toolutil.IsPermissionRefusal alone.
func roleHintRoutes() []roleHintRoute {
	with := func(base, more map[string]any) map[string]any {
		out := make(map[string]any, len(base)+len(more))
		maps.Copy(out, base)
		maps.Copy(out, more)
		return out
	}
	project := map[string]any{"project_id": "42"}
	group := map[string]any{"group_id": "10"}
	job := with(project, map[string]any{"job_id": 7})
	schedule := with(project, map[string]any{"schedule_id": 7})
	variable := with(schedule, map[string]any{"key": "K"})
	flag := with(project, map[string]any{"name": "dark_mode"})
	userList := with(project, map[string]any{"user_list_iid": 1})
	snippet := with(project, map[string]any{"snippet_id": 7})
	const milestones = `[{"id":7,"iid":1,"title":"v1.0"}]`
	return []roleHintRoute{
		{action: "audit_event.list_instance", params: map[string]any{}, hint: "administrator access"},
		{action: "audit_event.list_group", params: group, hint: "role"},
		{action: "audit_event.list_project", params: project, hint: "role"},
		{action: "dependency.list", params: project, hint: "Reporter role"},
		{action: "environment.delete", params: with(project, map[string]any{"environment_id": 7}), hint: "Developer role"},
		{action: "environment.stop", params: with(project, map[string]any{"environment_id": 7}), hint: "Developer role"},
		{action: "feature_flags.feature_flag_list", params: project, hint: "Developer role"},
		{action: "feature_flags.feature_flag_create", params: flag, hint: "Developer role"},
		{action: "feature_flags.feature_flag_update", params: flag, hint: "Developer role"},
		{action: "feature_flags.feature_flag_delete", params: flag, hint: "Developer role"},
		{action: "feature_flags.ff_user_list_list", params: project, hint: "Developer role"},
		{action: "feature_flags.ff_user_list_get", params: userList, hint: "Developer role"},
		{action: "feature_flags.ff_user_list_create", params: with(flag, map[string]any{"user_xids": "u1"}), hint: "Developer role"},
		{action: "feature_flags.ff_user_list_update", params: with(userList, map[string]any{"name": "beta"}), hint: "Developer role"},
		{action: "feature_flags.ff_user_list_delete", params: userList, hint: "Developer role"},
		{action: "group.group_member_add", params: with(group, map[string]any{"user_id": 5, "access_level": 30}), hint: "Owner role"},
		{action: "group.group_member_edit", params: with(group, map[string]any{"user_id": 5, "access_level": 30}), hint: "Owner role"},
		{action: "group.group_member_remove", params: with(group, map[string]any{"user_id": 5}), hint: "Owner role"},
		{action: "group.group_billable_member_remove", params: with(group, map[string]any{"user_id": 5}), hint: "Owner role"},
		{action: "group.group_milestone_delete", params: with(group, map[string]any{"milestone_iid": 1}), lookup: milestones, hint: "Planner role"},
		{action: "group.wiki_delete", params: with(group, map[string]any{"slug": "home"}), hint: "Planner role"},
		{action: "job.list", params: with(project, map[string]any{"pipeline_id": 9}), hint: "role"},
		{action: "job.list_project", params: project, hint: "role"},
		{action: "job.cancel", params: job, hint: "Developer role"},
		{action: "job.retry", params: job, hint: "Developer role"},
		{action: "job.erase", params: job, hint: "Maintainer role"},
		{action: "job.keep_artifacts", params: job, hint: "Developer role"},
		{action: "job.play", params: job, hint: "Developer+ role"},
		{action: "job.delete_artifacts", params: job, hint: "Maintainer+ role"},
		{action: "job.delete_project_artifacts", params: project, hint: "Maintainer+ role"},
		{action: "pipeline.schedule_list", params: project, hint: "Reporter role"},
		{action: "pipeline.schedule_create", params: with(project, map[string]any{"description": "nightly", "ref": "main", "cron": "0 1 * * *"}), hint: "Developer+ role"},
		{action: "pipeline.schedule_update", params: with(schedule, map[string]any{"description": "nightly"}), hint: "Maintainer+"},
		{action: "pipeline.schedule_delete", params: schedule, hint: "Maintainer+"},
		{action: "pipeline.schedule_run", params: schedule, hint: "Developer role"},
		{action: "pipeline.schedule_take_ownership", params: schedule, hint: "Maintainer+ role"},
		{action: "pipeline.schedule_create_variable", params: with(variable, map[string]any{"value": "v"}), hint: "schedule"},
		{action: "pipeline.schedule_get_variable", params: variable, hint: "Maintainer role"},
		{action: "pipeline.schedule_edit_variable", params: with(variable, map[string]any{"value": "v"}), hint: "schedule"},
		{action: "pipeline.schedule_delete_variable", params: variable, hint: "Maintainer"},
		{action: "project.member_edit", params: with(project, map[string]any{"user_id": 5, "access_level": 30}), hint: "access level"},
		{action: "project.member_delete", params: with(project, map[string]any{"user_id": 5}), hint: "Maintainer role"},
		{action: "project.milestone_delete", params: with(project, map[string]any{"milestone_iid": 1}), lookup: milestones, hint: "Planner role"},
		{action: "snippet.update", params: map[string]any{"snippet_id": 7, "title": "t"}, hint: "being the author"},
		{action: "snippet.delete", params: map[string]any{"snippet_id": 7}, hint: "being the author"},
		{action: "snippet.project_update", params: with(snippet, map[string]any{"title": "t"}), hint: "Maintainer role"},
		{action: "snippet.project_delete", params: snippet, hint: "Maintainer role"},
		{action: "wiki.delete", params: with(project, map[string]any{"slug": "home"}), hint: "Planner role"},
	}
}

// TestRoleHint_EveryCorrectedRoute_FollowsAPermissionRefusalAndNothingElse
// drives every action of [roleHintRoutes] against the five shapes of a GitLab
// refusal. A plain 403 and a plain 401 may be the role, so both carry the
// hint. A 403 that refuses the account itself, a 403 for the token's scope and
// a 401 for a revoked token are settled before any role is read, and a role
// named after one of them sends the reader to fix what is not wrong. A hint
// keyed on the 403 alone fails three of the five.
func TestRoleHint_EveryCorrectedRoute_FollowsAPermissionRefusalAndNothingElse(t *testing.T) {
	refusals := []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{name: "a plain 403", status: http.StatusForbidden, body: `{"message":"403 Forbidden"}`, wantHint: true},
		{name: "a plain 401", status: http.StatusUnauthorized, body: `{"message":"401 Unauthorized"}`, wantHint: true},
		{name: "a blocked account", status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked"}`},
		{name: "a scope the token lacks", status: http.StatusForbidden, body: `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`},
		{name: "a revoked token", status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`},
	}
	for _, route := range roleHintRoutes() {
		t.Run(string(route.action), func(t *testing.T) {
			for _, refusal := range refusals {
				t.Run(refusal.name, func(t *testing.T) {
					answer := refusedActionAnswer(t, route.action, route.params, route.lookup, refusal.status, refusal.body)
					_, suggestion, _ := strings.Cut(answer, "Suggestion:")
					if got := strings.Contains(suggestion, route.hint); got != refusal.wantHint {
						t.Errorf("%s = %q, names %q in its suggestion: %t, want %t", route.action, answer, route.hint, got, refusal.wantHint)
					}
				})
			}
		})
	}
}

// credentialHintActions are the actions whose suggestion for a 401 is about the
// calling token itself, so it stays when GitLab says it refused that token: a
// rotation revokes the token it was called with.
var credentialHintActions = []string{
	"access.token_group_rotate_self",
	"access.token_personal_rotate_self",
	"access.token_project_rotate_self",
}

// refusedRequestParams returns, per canonical action ID, the inputs an action
// has to be given beside its placeholders before it sends a request: one of
// several optional inputs it needs, or a value it checks itself. An action
// [TestEveryAction_AnswerNoHintIsAbout_CarriesNoSuggestion] reports as never
// refused by GitLab belongs here.
func refusedRequestParams(t *testing.T) map[string]map[string]any {
	t.Helper()
	// GOTMPDIR moves the test's directory out of the ones read by default.
	files := t.TempDir()
	t.Setenv(toolutil.ImportArchiveAllowlistEnv, files)
	t.Setenv(toolutil.UploadDirAllowlistEnv, files)
	archive := filepath.Join(files, "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatalf("write the archive to import: %v", err)
	}
	const (
		uuid   = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
		sha256 = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	)
	content := map[string]any{"content_base64": "AA=="}
	deployers := map[string]any{"deploy_access_levels": []any{map[string]any{"access_level": 40}}}
	destination := map[string]any{"url": "https://example.com/events"}
	rules := map[string]any{"rules": []any{map[string]any{"type": "custom"}}}
	reorder := map[string]any{"move_after_id": 8}
	bucket := map[string]any{"google_project": "project"}
	return map[string]map[string]any{
		"access.invite_group":                         {"user_id": 7},
		"access.invite_project":                       {"user_id": 7},
		"admin.active_context_collection_update":      {"queue_shard_count": 1},
		"admin.alert_metric_image_upload":             content,
		"admin.credit_card_validation_update":         {"credit_card_mask_number": "1234"},
		"admin.namespace_compute_minutes_create":      {"packs": []any{map[string]any{"number_of_minutes": 10, "expires_at": "2030-01-01", "purchase_xid": "A-1"}}},
		"admin.offline_export_create":                 {"gcs_adc_configuration": bucket, "entities": []any{map[string]any{"full_path": "group"}}},
		"admin.offline_import_create":                 {"gcs_adc_configuration": bucket, "entities": []any{map[string]any{"source_type": "group_entity", "source_full_path": "group", "destination_namespace": "other"}}},
		"admin.secure_file_create":                    content,
		"admin.sidekiq_queue_delete":                  {"user": "root"},
		"admin.terraform_state_write":                 {"state": map[string]any{"version": 4}},
		"attestation.list":                            {"subject_digest": sha256},
		"audit_event.stream_create_group":             destination,
		"audit_event.stream_create_instance":          destination,
		"ci_catalog.get":                              {"full_path": "group/project"},
		"compliance.framework_update":                 {"name": "SOC 2"},
		"compliance.project_framework_set":            {"framework_ids": []any{7}},
		"compliance.requirement_update":               {"name": "Reviews"},
		"compliance_policy.store_group_create":        rules,
		"compliance_policy.store_organization_create": rules,
		"duo.agent_audit_event_create":                {"events": []any{map[string]any{"event_name": "started", "cloud_event_id": uuid, "occurred_at": "2026-01-01T00:00:00Z"}}},
		"duo.agent_identity_register":                 {"machine_fingerprint": sha256},
		"duo.code_completion":                         {"current_file": map[string]any{"file_name": "main.go", "content_above_cursor": "package main"}},
		"duo.workflow_session_file_upload":            {"file_path": "", "content_base64": "AA=="},
		"environment.protected_protect":               deployers,
		"group.application_update":                    {"name": "app"},
		"group.approval_rule_update":                  {"name": "rule"},
		"group.epic_issue_update":                     {"adjacent_id": "8", "relative_position": "AFTER"},
		"group.group_board_create_list":               {"label_id": 7},
		"group.group_import_file":                     {"file": archive},
		"group.group_upload":                          content,
		"group.placeholder_reassignment_upload":       content,
		"group.protected_env_protect":                 deployers,
		"group.push_rule_add":                         {"prevent_secrets": true},
		"group.upload_avatar":                         content,
		"group.wiki_upload_attachment":                content,
		"issue.metric_image_upload":                   content,
		"issue.namespace_work_item_child_reorder":     reorder,
		"issue.work_item_child_reorder":               reorder,
		"merge_request.dependency_create":             {"blocking_merge_request_id": 8},
		"package.publish":                             content,
		"package.publish_and_link":                    content,
		"package.publish_directory":                   {"directory_path": files},
		"project.dependency_firewall_evaluate_cache":  {"packages": []any{map[string]any{"ecosystem": "npm", "name": "left-pad", "version": "1.0.0"}}},
		"project.import_from_file":                    content,
		"project.pull_mirror_configure":               {"enabled": true},
		"project.push_rule_add":                       {"prevent_secrets": true},
		"project.relation_import":                     content,
		"project.upload":                              content,
		"project.upload_avatar":                       content,
		"release.link_create_batch":                   {"links": []any{map[string]any{"name": "notes", "url": "https://example.com/notes"}}},
		"repository.blob_batch":                       {"files": []any{map[string]any{"path": "README.md"}}},
		"repository.merge_base":                       {"refs": []any{"main", "next"}},
		"security_attribute.bulk_update":              {"mode": "ADD", "group_ids": []any{7}},
		"security_attribute.create":                   {"attributes": []any{map[string]any{"name": "Tier", "description": "Tier 1", "color": "#FF0000"}}},
		"security_finding.remediation_schedule":       {"updates": []any{map[string]any{"finding_uuid": uuid, "due_date": "2030-01-01"}}},
		"user.application_update":                     {"name": "app"},
		"user.preferences_update":                     {"view_diffs_file_by_file": true},
		"user.upload_avatar":                          content,
		"wiki.upload_attachment":                      content,
	}
}

// unreportedRefusalActions are the actions whose error never is the refusal of
// a request, so [TestEveryAction_AnswerNoHintIsAbout_CarriesNoSuggestion]
// judges nothing of them: the address of an archive is built without asking
// GitLab, and a directory of packages and a batch of release links report each
// refused entry in their output and go on to the next.
var unreportedRefusalActions = []string{
	"package.publish_directory",
	"release.link_create_batch",
	"repository.archive",
}

// rewordedForbiddenActions are the actions whose 403 client-go replaces with a
// sentence of its own. They are judged like the rest, and named because that
// sentence does not show the status it came from.
var rewordedForbiddenActions = []string{
	"user.activate",
	"user.approve",
	"user.deactivate",
	"user.disable_two_factor",
	"user.reject",
	"user.unblock",
}

// TestEveryAction_AnswerNoHintIsAbout_CarriesNoSuggestion drives every action
// of the self-managed Ultimate catalog against a GitLab that refuses the
// token's scope, one that refuses the account and one that refuses the token,
// and requires an answer with no suggestion: what a handler suggests is a role,
// a license, an owner or an argument to check, and none of the three refusals
// is about one. [roleHintRoutes] holds the hint itself for the actions it
// lists; this holds that no other action gives one where it cannot be right,
// [credentialHintActions] aside.
//
// The fourth answer carries a status GitLab gives to nothing, so no handler
// can have written a hint for it: a suggestion there is keyed on no cause, and
// follows a rate limit and an instance that is down as well.
//
// Every action has a placeholder in each required input and what
// [refusedRequestParams] adds, and one whose error is not the refusal fails
// unless it is named in [unreportedRefusalActions] or
// [rewordedForbiddenActions], so an action this cannot judge is never passed
// over in silence. Every request is refused, so what is judged is the first
// one an action does not go on without. What it is told of a later one is for
// the tests of the package that sends it and the review: nothing here fails
// when there is no such test.
func TestEveryAction_AnswerNoHintIsAbout_CarriesNoSuggestion(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	for name, refusal := range map[string]struct {
		status   int
		body     string
		hinted   []string
		reworded []string
	}{
		"a status no hint is for": {status: http.StatusTeapot, body: `{"message":"418 I'm a teapot"}`},
		"a scope the token lacks": {status: http.StatusForbidden, body: `{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"api"}`, reworded: rewordedForbiddenActions},
		"a blocked account":       {status: http.StatusForbidden, body: `{"message":"403 Forbidden - Your account has been blocked"}`, reworded: rewordedForbiddenActions},
		"a revoked token":         {status: http.StatusUnauthorized, body: `{"error":"invalid_token","error_description":"Token was revoked. You have to re-authorize from the user."}`, hinted: credentialHintActions},
	} {
		t.Run(name, func(t *testing.T) {
			// A server of its own rather than [testutil.NewTestClient], which
			// would write a placeholder request for every action into the
			// request inventory.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, refusal.status, refusal.body)
			}))
			t.Cleanup(srv.Close)
			client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: "test-token", DisableRetries: true})
			if err != nil {
				t.Fatalf("create the refused GitLab client: %v", err)
			}
			params := refusedRequestParams(t)
			named := slices.Concat(unreportedRefusalActions, refusal.reworded)
			for _, action := range mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Actions() {
				id := string(action.ID)
				answer := errorWithPlaceholdersAnd(action, params[id])
				delete(params, id)
				reported := strings.Contains(answer, strconv.Itoa(refusal.status)) || strings.Contains(answer, "GitLab rejected the token")
				if reported == slices.Contains(named, id) {
					t.Errorf("%s answers %q, which is GitLab's refusal: %t, want %t: give it what it needs to send a request in refusedRequestParams, or correct the list that names it", id, answer, reported, !reported)
				}
				// The answer to a HEAD has no body, so nothing there tells a
				// refused credential from a missing role.
				want := slices.Contains(refusal.hinted, id)
				if id != "branch.exists" && strings.Contains(answer, "Suggestion:") != want {
					t.Errorf("%s answers %q, carries a suggestion: %t, want %t", id, answer, !want, want)
				}
			}
			for id := range params {
				t.Errorf("refusedRequestParams names %s, which the catalog does not serve", id)
			}
		})
	}
}

// administratorPrefixes open the IDs of the actions whose routes run
// authenticated_as_admin! before anything else, and answer anybody else with a
// plain 403.
var administratorPrefixes = []string{"admin.sidekiq_", "ci_variable.instance_", "runner.controller_"}

// TestAdministratorActions_Refused_SayWhatGitLabAsksFor holds the suggestion a
// plain 403 brings on each action of [administratorPrefixes] to what GitLab
// checks: the user is an administrator, and the token carries admin_mode where
// the instance has Admin Mode on. GitLab has no scope called admin.
func TestAdministratorActions_Refused_SayWhatGitLabAsksFor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))
	t.Cleanup(srv.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: "test-token", DisableRetries: true})
	if err != nil {
		t.Fatalf("create the refused GitLab client: %v", err)
	}
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	judged := 0
	for _, action := range mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Actions() {
		if !slices.ContainsFunc(administratorPrefixes, func(prefix string) bool { return strings.HasPrefix(string(action.ID), prefix) }) {
			continue
		}
		judged++
		t.Run(string(action.ID), func(t *testing.T) {
			extra := map[string]any{}
			if action.ID == "admin.sidekiq_queue_delete" {
				extra["user"] = "root"
			}
			answer := errorWithPlaceholdersAnd(action, extra)
			if _, suggestion, _ := strings.Cut(answer, "Suggestion: "); !strings.HasPrefix(suggestion, toolutil.HintAdministrator) {
				t.Errorf("%s answers %q, want the suggestion %q", action.ID, answer, toolutil.HintAdministrator)
			}
		})
	}
	if judged < 20 {
		t.Errorf("%d actions judged, want every Sidekiq, instance variable and runner controller action", judged)
	}
}

// tokenOnlyActions are the actions whose route asks for a signed-in user, or
// for nobody, and for no permission, so GitLab answers it with a plain 401 only
// when it refused the token (the user routes, the global notification settings
// and the caller's snippets run authenticate!, and the group list runs the API
// guard alone).
var tokenOnlyActions = []string{
	"group.list",
	"group.search",
	"issue.list_all",
	"merge_request.list_global",
	"snippet.list",
	"user.current",
	"user.current_user_status",
	"user.emails",
	"user.gpg_keys",
	"user.me",
	"user.notification_global_get",
	"user.ssh_keys",
	"user.upload_avatar",
}

// TestTokenOnlyActions_PlainUnauthorized_SayTheTokenWasRefused holds the
// suggestion each of [tokenOnlyActions] gives for a plain 401 to the one thing
// that answer can mean. A scope is not it, since GitLab refuses a missing one
// with 403, nor is an argument of the call.
func TestTokenOnlyActions_PlainUnauthorized_SayTheTokenWasRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusUnauthorized, `{"message":"401 Unauthorized"}`)
	}))
	t.Cleanup(srv.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: srv.URL, GitLabToken: "test-token", DisableRetries: true})
	if err != nil {
		t.Fatalf("create the refused GitLab client: %v", err)
	}
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate})
	for _, id := range tokenOnlyActions {
		t.Run(id, func(t *testing.T) {
			action, ok := catalog.Action(actioncatalog.ActionID(id))
			if !ok {
				t.Fatalf("%s is not in the catalog", id)
			}
			params := map[string]any{}
			if id == "user.upload_avatar" {
				params["content_base64"] = "AA=="
			}
			answer := errorWithPlaceholdersAnd(action, params)
			_, suggestion, _ := strings.Cut(answer, "Suggestion: ")
			if !strings.Contains(suggestion, "refused the token itself, not for a missing permission") || strings.Contains(suggestion, "scope") {
				t.Errorf("%s answers %q, want a suggestion about the token alone", id, answer)
			}
		})
	}
}

// errorWithPlaceholdersAnd runs action with a placeholder in every required
// input, and in one group of a rule over several, and the inputs of extra over
// them, and returns the text of its error, or "" for none.
func errorWithPlaceholdersAnd(action actioncatalog.Action, extra map[string]any) string {
	props, _ := action.Route.InputSchema["properties"].(map[string]any)
	names := requiredInputs(action.Route.InputSchema)
	if groups := actioncatalog.RequiredParamAlternatives(action.Route.InputSchema); len(groups) > 0 {
		names = slices.Concat(names, groups[0])
	}
	params := map[string]any{}
	for _, name := range names {
		prop, _ := props[name].(map[string]any)
		params[name] = placeholderParam(name, prop)
	}
	maps.Copy(params, dateInputCompanions[string(action.ID)])
	maps.Copy(params, extra)
	if _, err := action.Route.Handler(context.Background(), params); err != nil {
		return err.Error()
	}
	return ""
}

// notADateInput declares the date-named inputs that are not dates, keyed by
// canonical action ID and input name, each with what the input is instead.
// The name is what [isDateNamedInput] judges, and a name alone cannot tell a
// date from a ref that happens to be called "from"; this table is where that
// is said. A row no input of the catalog matches fails the test, so a renamed
// input cannot leave a stale excuse behind.
var notADateInput = map[string]string{
	"repository.compare from":                  "a branch, tag or commit SHA to compare from",
	"repository.changed_paths from":            "a branch, tag or commit SHA to compare from",
	"repository.diff_stats from":               "a branch, tag or commit SHA to compare from",
	"repository.diverging_commits from":        "a branch, tag or commit SHA to compare from",
	"repository.changelog_add from":            "the commit SHA or tag the changelog range starts at",
	"repository.changelog_generate from":       "the commit SHA or tag the changelog range starts at",
	"admin.terraform_state_get versions_after": "the end_cursor of the versions page of the previous answer, paged by versions_first rather than first",
	"search.glql after":                        "the endCursor of the previous GLQL page, a cursor the query's limit sizes rather than a first or last",
}

// dateInputName matches the input names that carry a date or a timestamp
// across the catalog: the suffixes GitLab gives them (created_at,
// created_after, created_before, due_date, marked_for_deletion_on) and the
// bare names a few endpoints use (date, from, since, until, and before and
// after where they are not cursors).
var dateInputName = regexp.MustCompile(`(^|_)(at|after|before|date|on)$|^(date|from|since|until)$`)

// isDateNamedInput reports whether the input named name, described by prop,
// in an input schema whose properties are props, is one a caller writes a
// date into. An input with an enum is a keyword, not a free date
// (clear_status_after), and before and after beside a first or last are the
// cursors of a GraphQL connection rather than dates.
func isDateNamedInput(name string, prop, props map[string]any) bool {
	if !dateInputName.MatchString(name) || !schemaAcceptsString(prop) {
		return false
	}
	if _, keyword := prop["enum"]; keyword {
		return false
	}
	if name == "after" || name == "before" {
		_, first := props["first"]
		_, last := props["last"]
		return !first && !last
	}
	return true
}

// schemaAcceptsString reports whether a property schema's type admits a string.
func schemaAcceptsString(prop map[string]any) bool {
	switch typ := prop["type"].(type) {
	case string:
		return typ == "string"
	case []any:
		return slices.Contains(typ, any("string"))
	}
	return false
}

// requiredInputs returns the names a schema's required list holds, whichever
// of the two slice types the schema was built with.
func requiredInputs(schema map[string]any) []string {
	switch required := schema["required"].(type) {
	case []string:
		return required
	case []any:
		names := make([]string, 0, len(required))
		for _, r := range required {
			if name, ok := r.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// dateInputCompanions holds, per canonical action ID, the inputs an action
// validates before it reads its dates that no placeholder can satisfy: a
// value from a closed list the schema does not enumerate, or one of two
// inputs the handler requires either of. Without them the action refuses for
// the companion and the date is never reached.
var dateInputCompanions = map[string]map[string]any{
	"access.token_group_create":   {"scopes": []any{"api"}},
	"access.token_project_create": {"scopes": []any{"api"}},
	"group.group_member_add":      {"user_id": 7},
	"group.group_member_share":    {"group_access": 30},
	"project.member_add":          {"user_id": 7},
}

// placeholderParam returns a value a handler accepts for the required input
// name, so that driving an action reaches the input under test rather than
// stopping at a required field the test left out.
func placeholderParam(name string, prop map[string]any) any {
	if values, ok := prop["enum"].([]any); ok && len(values) > 0 {
		return values[0]
	}
	typ, _ := prop["type"].(string)
	if types, ok := prop["type"].([]any); ok {
		for _, candidate := range types {
			if s, _ := candidate.(string); s != "null" {
				typ = s
				break
			}
		}
	}
	switch typ {
	case "integer", "number":
		return 7
	case "boolean":
		return true
	case "array":
		items, _ := prop["items"].(map[string]any)
		return []any{placeholderParam(name, items)}
	case "object":
		return map[string]any{}
	}
	switch {
	case dateInputName.MatchString(name):
		return "2030-01-01"
	case strings.Contains(name, "url"):
		return "https://example.com/x"
	case strings.Contains(name, "path"):
		return "group/project"
	case name == "search":
		// A search of one byte is refused by orbit.grep, which takes two.
		return "stock"
	}
	return "7"
}

// TestEveryDateInput_RefusesAValueThatIsNotADate drives every date-named
// input of the Ultimate catalog with a value that is not a date, through the
// action's own catalog handler, and requires a refusal that quotes the value
// before any request reaches GitLab.
//
// It is the gate issue 1308 asked for. Eighty-four sites read a timestamp
// through a parser that answered nil for what it could not read and a dozen
// more wrote their own `if err == nil` guard, so a malformed date was dropped
// and the call went on: a list answered unfiltered, a note was dated now
// rather than when it was asked to be, an SSH key and an invitation were
// granted with no expiry, and each was reported as a success. One test per
// site would have been a hundred tests that a new site is not obliged to
// join; this one enumerates the served inputs, so a new date input is held to
// the rule the day it is published.
func TestEveryDateInput_RefusesAValueThatIsNotADate(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate})
	declared := make(map[string]bool, len(notADateInput))
	drivenActions := make(map[string]bool)
	driven := 0
	for _, input := range dateNamedInputs(catalog.Actions()) {
		key := string(input.action.ID) + " " + input.name
		if _, excused := notADateInput[key]; excused {
			declared[key] = true
			continue
		}
		driven++
		drivenActions[string(input.action.ID)] = true
		t.Run(key, func(t *testing.T) {
			assertDateInputRefused(t, input, &requests)
		})
	}
	if driven == 0 {
		t.Fatal("no date-named input was found in the Ultimate catalog, so the rule judged nothing")
	}
	for key := range notADateInput {
		if !declared[key] {
			t.Errorf("notADateInput declares %q, which no date-named input of the catalog matches: drop the row", key)
		}
	}
	for id := range dateInputCompanions {
		if !drivenActions[id] {
			t.Errorf("dateInputCompanions names %q, which drives no date-named input of the catalog: drop the row", id)
		}
	}
}

// dateNamedInput is one date-named input of a catalog action, with the
// properties of the schema it sits in.
type dateNamedInput struct {
	action actioncatalog.Action
	name   string
	props  map[string]any
}

// dateNamedInputs lists every date-named input of actions, in action order and
// then by name.
func dateNamedInputs(actions []actioncatalog.Action) []dateNamedInput {
	var inputs []dateNamedInput
	for _, action := range actions {
		props, _ := action.Route.InputSchema["properties"].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(props)) {
			prop, _ := props[name].(map[string]any)
			if isDateNamedInput(name, prop, props) {
				inputs = append(inputs, dateNamedInput{action: action, name: name, props: props})
			}
		}
	}
	return inputs
}

// assertDateInputRefused drives input's action through its catalog handler
// with "not-a-date" in the input and a placeholder in every other required
// one, and requires a refusal naming the input and quoting the value, sent
// before requests counted any request.
func assertDateInputRefused(t *testing.T, input dateNamedInput, requests *atomic.Int64) {
	t.Helper()
	const notADate = "not-a-date"
	params := map[string]any{input.name: notADate}
	for _, field := range requiredInputs(input.action.Route.InputSchema) {
		if field != input.name {
			fieldProp, _ := input.props[field].(map[string]any)
			params[field] = placeholderParam(field, fieldProp)
		}
	}
	maps.Copy(params, dateInputCompanions[string(input.action.ID)])
	requests.Store(0)
	result, err := input.action.Route.Handler(context.Background(), params)
	if err == nil {
		t.Fatalf("%s with %s=%q answered %v with no error, want a refusal", input.action.ID, input.name, notADate, result)
	}
	if !strings.Contains(err.Error(), strconv.Quote(notADate)) || !strings.Contains(err.Error(), input.name) {
		t.Errorf("%s with %s=%q error = %q, want one naming the input and quoting the value", input.action.ID, input.name, notADate, err)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("%s with %s=%q sent %d request(s) before refusing, want none", input.action.ID, input.name, notADate, got)
	}
}

// refusingTransport counts the requests a client hands it and sends none, so
// a client built for GitLab.com can be driven without reaching it.
type refusingTransport struct {
	// requests is what the test asserts stayed at zero.
	requests *atomic.Int64
}

// RoundTrip counts the request and refuses it.
func (r refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.requests.Add(1)
	return nil, fmt.Errorf("%s %s was sent by a client that sends nothing", req.Method, req.URL.Path)
}

// TestEveryRootAlternative_IsRefusedByTheHandlerBeforeAnyRequest drives every
// action of the Ultimate catalog whose input schema states alternatives at
// its root, as toolutil.SchemaAnyOfRequired and SchemaOneOfRequired write
// them, through the action's own catalog handler with a placeholder in every
// required input and no name of any group, and requires a refusal that names
// a name of every group before any request reaches GitLab. An action whose
// groups are exclusive is also sent two of them, and refused the same way.
// The actions are the self-managed catalog's and, through a client that sends
// nothing, those only GitLab.com's catalog holds, orbit.grep among them.
//
// No served input schema carries such a rule at its root, since the
// Anthropic Messages API refuses a tool list holding one, and the meta
// tool's params check leaves it to the handler under every mode (issue
// 1884), so on the individual and meta surfaces the handler is the only
// thing that holds a call to it. The
// seventeen actions that state one were found by reading every override and
// the one schema that writes an anyOf by hand, and one of them, the registry
// protection create, posted the rule GitLab refuses; this enumerates the
// catalog instead, so the next action that states alternatives is held to
// the rule the day it is published.
func TestEveryRootAlternative_IsRefusedByTheHandlerBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	dotCom := newGitLabDotComClient(t)
	dotCom.GL().HTTPClient().Transport = refusingTransport{requests: &requests}
	actions := slices.Concat(
		mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
		mustBuildActionCatalog(t, dotCom, ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
	)
	driven := map[actioncatalog.ActionID]bool{}
	for _, action := range actions {
		groups := actioncatalog.RequiredParamAlternatives(action.Route.InputSchema)
		if len(groups) == 0 || driven[action.ID] {
			continue
		}
		driven[action.ID] = true
		t.Run(string(action.ID), func(t *testing.T) {
			props, _ := action.Route.InputSchema["properties"].(map[string]any)
			withNames := func(params map[string]any, names ...string) map[string]any {
				params = maps.Clone(params)
				for _, name := range names {
					prop, _ := props[name].(map[string]any)
					params[name] = placeholderParam(name, prop)
				}
				return params
			}
			required := withNames(map[string]any{}, requiredInputs(action.Route.InputSchema)...)
			assertAlternativesRefused(t, action, "naming no group", required, groups, &requests)
			if len(groups) > 1 && actioncatalog.RequiredParamAlternativesExclusive(action.Route.InputSchema) {
				both := withNames(required, slices.Concat(groups[0], groups[1])...)
				assertAlternativesRefused(t, action, "naming two groups", both, groups, &requests)
			}
		})
	}
	// One action of each catalog, so a catalog that was not read is a failure
	// rather than a rule that judged nothing.
	if !driven["package.registry_rule_create"] || !driven["orbit.grep"] {
		t.Errorf("drove %v, want package.registry_rule_create and orbit.grep among them", slices.Sorted(maps.Keys(driven)))
	}
}

// assertAlternativesRefused calls action's catalog handler with params and
// requires an error that names a name of every one of groups, sent before
// requests counted any request.
func assertAlternativesRefused(t *testing.T, action actioncatalog.Action, call string, params map[string]any, groups [][]string, requests *atomic.Int64) {
	t.Helper()
	requests.Store(0)
	result, err := action.Route.Handler(context.Background(), params)
	if err == nil {
		t.Fatalf("%s %s with %v answered %v with no error, want a refusal", action.ID, call, params, result)
	}
	for _, group := range groups {
		if !slices.ContainsFunc(group, func(name string) bool { return strings.Contains(err.Error(), name) }) {
			t.Errorf("%s %s error = %q, want one naming one of %v", action.ID, call, err, group)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("%s %s sent %d request(s) before refusing, want none", action.ID, call, got)
	}
}

// TestEveryUnservableEnum_IsRefusedByTheHandlerBeforeAnyRequest drives every
// enum of the catalog that no served schema carries (an enum that is not a
// list of non-empty strings, toolutil.ServableEnum) with a value outside it,
// through the action's catalog handler, and requires the enum guard's own
// refusal, which names the parameter, made before any request reaches
// GitLab. The actions are the
// self-managed catalog's and those only GitLab.com's catalog holds.
//
// The individual tool and the meta definitions state such an enum's values
// in prose, since Gemini refuses the whole request for one (issue 1508), and
// the dynamic surface validates nothing against a schema, so on every
// surface the handler is the one thing that holds a call to the set. This
// enumerates the catalog instead of listing the actions, so the next enum of
// integers an override states is held the day it is published, and an enum
// placed where the drive cannot reach fails here rather than going
// unguarded.
func TestEveryUnservableEnum_IsRefusedByTheHandlerBeforeAnyRequest(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	dotCom := newGitLabDotComClient(t)
	dotCom.GL().HTTPClient().Transport = refusingTransport{requests: &requests}
	actions := slices.Concat(
		mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
		mustBuildActionCatalog(t, dotCom, ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
	)
	driven, nullDriven := map[actioncatalog.ActionID]bool{}, map[actioncatalog.ActionID]bool{}
	for _, action := range actions {
		paths := toolutil.UnservableEnums(action.Route.InputSchema)
		if len(paths) == 0 || driven[action.ID] {
			continue
		}
		driven[action.ID] = true
		t.Run(string(action.ID), func(t *testing.T) {
			props, _ := action.Route.InputSchema["properties"].(map[string]any)
			base := map[string]any{}
			for _, name := range requiredInputs(action.Route.InputSchema) {
				prop, _ := props[name].(map[string]any)
				base[name] = placeholderParam(name, prop)
			}
			for _, path := range paths {
				t.Run(path, func(t *testing.T) {
					assertEnumValueRefused(t, action, base, path, false, &requests)
				})
				// A null element of a list of integers decodes to 0, which
				// the handler sends, so a list item is driven with a null too.
				if strings.HasSuffix(path, "/items") {
					nullDriven[action.ID] = true
					t.Run(path+"/null", func(t *testing.T) {
						assertEnumValueRefused(t, action, base, path, true, &requests)
					})
				}
			}
		})
	}
	// One action of each kind the issue named, so a catalog that was not
	// read, or a drive that judged nothing, is a failure.
	want := []actioncatalog.ActionID{"branch.protect", "project.member_add", "environment.protected_protect", "group.protected_env_update"}
	if missing := slices.DeleteFunc(slices.Clone(want), func(id actioncatalog.ActionID) bool { return driven[id] }); len(missing) > 0 {
		t.Errorf("drove %v, want %v among them", slices.Sorted(maps.Keys(driven)), missing)
	}
	wantNull := []actioncatalog.ActionID{"admin.broadcast_message_create", "admin.broadcast_message_update"}
	if missing := slices.DeleteFunc(slices.Clone(wantNull), func(id actioncatalog.ActionID) bool { return nullDriven[id] }); len(missing) > 0 {
		t.Errorf("drove a null list item in %v, want %v among them", slices.Sorted(maps.Keys(nullDriven)), missing)
	}
}

// idOrPathText matches the description of a param that names one thing by its
// ID or by its path, in the wordings the inputs use.
var idOrPathText = regexp.MustCompile(`(?i)\b(ID or (URL-encoded |full )?path|path or (numeric )?ID)\b`)

// idOrPathNames are the params that name a project or a group by either,
// whatever their description says.
var idOrPathNames = []string{"project_id", "group_id", "target_project_id", "target_group_id"}

// TestEveryIDOrPath_TakenAsText_IsPublishedAsANumberToo holds every param of
// the catalog that takes an ID or a path as text, by its name
// ([idOrPathNames]) or by what its description offers ([idOrPathText]), to
// taking the numeric ID as a number as well. The individual tools publish the
// action's input schema as their own and the SDK validates a call against it
// before the handler decodes anything, so an ID published as a string alone
// refuses the number GitLab itself answers with, which a model passes on as it
// read it, and a param declared as a plain string refuses it on every surface.
// The actions are the self-managed catalog's and those only GitLab.com's
// catalog holds.
func TestEveryIDOrPath_TakenAsText_IsPublishedAsANumberToo(t *testing.T) {
	actions := slices.Concat(
		mustBuildActionCatalog(t, testutil.NewTestClient(t, http.NotFoundHandler()), ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
		mustBuildActionCatalog(t, newGitLabDotComClient(t), ActionCatalogOptions{Tier: edition.Ultimate}).Actions(),
	)
	judged := map[string]bool{}
	for _, action := range actions {
		props, _ := action.Route.InputSchema["properties"].(map[string]any)
		for name := range props {
			prop, _ := props[name].(map[string]any)
			description, _ := prop["description"].(string)
			types := publishedTypes(prop)
			call := string(action.ID) + "/" + name
			if judged[call] || !slices.Contains(types, "string") ||
				!slices.Contains(idOrPathNames, name) && !idOrPathText.MatchString(description) {
				continue
			}
			judged[call] = true
			t.Run(call, func(t *testing.T) {
				if !slices.Contains(types, "integer") {
					t.Errorf("%s publishes %s as %v, want integer beside string", action.ID, name, types)
				}
			})
		}
	}
	// One action of each shape an ID is declared in: the shared reflection, a
	// schema of the package's own, an optional scope, a second project or group,
	// and each wording of a param of another name.
	want := []string{
		"project.get/project_id", "snippet.project_create/project_id", "search.code/group_id",
		"issue.link_create/target_project_id", "group.epic_related_create/target_group_id",
		"group.epic_todo_create/full_path", "user.namespace_get/id", "project.transfer/namespace",
		"project.import_from_file/namespace", "repository.commit_create/start_project", "admin.feature_set/organization",
	}
	if missing := slices.DeleteFunc(want, func(call string) bool { return judged[call] }); len(missing) > 0 {
		t.Errorf("judged %d IDs, want %v among them", len(judged), missing)
	}
}

// TestIDOrPathParams_GivenAsANumber_ReachGitLab calls an action of each package
// that took such a param as text alone with the number GitLab answers, and
// verifies that the request names it. They refused the number while decoding
// it, on every surface, before a request was sent.
func TestIDOrPathParams_GivenAsANumber_ReachGitLab(t *testing.T) {
	for _, tc := range []struct {
		id     actioncatalog.ActionID
		params map[string]any
		want   string
	}{
		{"admin.feature_set", map[string]any{"name": "flag", "value": true, "organization": 4207}, `"organization":"4207"`},
		{"admin.feature_set", map[string]any{"name": "flag", "value": true, "runner": 4207}, `"runner":"4207"`},
		{"group.emoji_epic_note_list", map[string]any{"full_path": 4207, "epic_iid": 3, "note_id": 5}, "/groups/4207/epics/3/notes/5/award_emoji"},
		{"group.epic_discussion_resolve", map[string]any{"full_path": 4207, "epic_id": 3, "discussion_id": "abc", "resolved": true}, "/groups/4207/epics/3/discussions/abc"},
		{"group.epic_related_create", map[string]any{"full_path": 9, "epic_iid": 3, "target_group_id": 4207, "target_epic_iid": 5}, `"target_group_id":"4207"`},
		{"group.epic_related_link_list", map[string]any{"full_path": 4207}, "/groups/4207/related_epic_links"},
		{"group.epic_todo_create", map[string]any{"full_path": 4207, "epic_iid": 3}, "/groups/4207/epics/3/todo"},
		{"issue.link_create", map[string]any{"project_id": 9, "issue_iid": 3, "target_project_id": 4207, "target_issue_iid": 5}, `"target_project_id":"4207","target_issue_iid":"5"`},
		{"project.fork", map[string]any{"project_id": 9, "namespace": 4207}, `"namespace":"4207"`},
		{"project.import_from_url", map[string]any{"path": "copy", "url": "https://example.com/export.tar.gz", "namespace": 4207}, `"namespace":"4207"`},
		{"project.transfer", map[string]any{"project_id": 9, "namespace": 4207}, `"namespace":"4207"`},
		{"repository.commit_create", map[string]any{
			"project_id": 9, "branch": "topic", "commit_message": "m", "start_project": 4207,
			"actions": []any{map[string]any{"action": "create", "file_path": "a.txt", "content": "a"}},
		}, `"start_project":"4207"`},
		{"user.namespace_get", map[string]any{"id": 4207}, "/namespaces/4207"},
	} {
		t.Run(string(tc.id)+" "+tc.want, func(t *testing.T) {
			var mu sync.Mutex
			var sent strings.Builder
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("reading the request body: %v", err)
				}
				if strings.HasSuffix(r.URL.Path, "/version") || strings.HasSuffix(r.URL.Path, "/metadata") {
					testutil.RespondJSON(w, http.StatusOK, `{"version":"19.7.0-ee"}`)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				_, _ = fmt.Fprintf(&sent, "%s %s %s\n", r.Method, r.URL.Path, body)
				testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"read"}`)
			}))
			action, ok := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Action(tc.id)
			if !ok {
				t.Fatalf("%s missing from catalog", tc.id)
			}
			_, err := action.Route.Handler(t.Context(), tc.params)
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(sent.String(), tc.want) {
				t.Errorf("%s sent %q and answered %v, want a request that names %s", tc.id, sent.String(), err, tc.want)
			}
		})
	}
}

// publishedTypes returns the types a schema property states, whether it
// states one or a list of them.
func publishedTypes(prop map[string]any) []string {
	switch stated := prop["type"].(type) {
	case string:
		return []string{stated}
	case []any:
		types := make([]string, 0, len(stated))
		for _, one := range stated {
			if text, ok := one.(string); ok {
				types = append(types, text)
			}
		}
		return types
	}
	return nil
}

// enumGuardRefusal is the wording of the refusal toolutil's enum guard makes,
// which no decoder error and no domain check shares. Requiring it is what
// makes the drive below about the guard: a protected environment's level
// outside its set is also refused by toolutil.CheckEnvironmentProtect, and a
// word sent for an integer by the decoder, both naming the parameter before
// any request, so a refusal that merely names it would pass with the guard
// removed.
const enumGuardRefusal = "which is not one of the values it takes"

// assertEnumValueRefused calls action's catalog handler with base and, at
// path, a value outside the enum the schema states there (a null when
// nullItem is set, for a path that ends at a list's items), and requires the
// enum guard's refusal (a toolutil.ParamValidationError in its wording)
// naming the parameter the path starts at, made before any request reaches
// GitLab (counted by requests).
func assertEnumValueRefused(t *testing.T, action actioncatalog.Action, base map[string]any, path string, nullItem bool, requests *atomic.Int64) {
	t.Helper()
	segments := strings.Split(path, "/")
	node := schemaNodeAt(action.Route.InputSchema, segments)
	enum, ok := enumMembers(node["enum"])
	if !ok || len(enum) == 0 {
		t.Errorf("%s states an enum at %s as %#v, which this drive cannot read as a list of members", action.ID, path, node["enum"])
		return
	}
	outside := valueOutsideEnum(enum)
	if nullItem {
		if slices.Contains(enum, nil) {
			return // a set that lists null takes a null element
		}
		outside = nil
	}
	reach, ok := paramReaching(segments, outside)
	if !ok {
		t.Errorf("%s states an enum at %s, which this drive cannot reach and the handler's guard does not read", action.ID, path)
		return
	}
	params := maps.Clone(base)
	maps.Copy(params, reach)
	requests.Store(0)
	result, err := action.Route.Handler(context.Background(), params)
	if err == nil {
		t.Errorf("%s with %s %v answered %v with no error, want a refusal", action.ID, path, outside, result)
		return
	}
	if _, validation := errors.AsType[*toolutil.ParamValidationError](err); !validation || !strings.Contains(err.Error(), enumGuardRefusal) {
		t.Errorf("%s with %s %v error = %q (%T), want the enum guard's ParamValidationError saying %q", action.ID, path, outside, err, err, enumGuardRefusal)
	}
	if name := segments[1]; !strings.Contains(err.Error(), name) {
		t.Errorf("%s with %s %v error = %q, want one naming %s", action.ID, path, outside, err, name)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("%s with %s %v sent %d request(s) before refusing, want none", action.ID, path, outside, got)
	}
}

// schemaNodeAt returns the subschema of schema that segments, the parts of a
// path toolutil.UnservableEnums reports, lead to, and nil when they lead to
// none.
func schemaNodeAt(schema map[string]any, segments []string) map[string]any {
	node := schema
	for _, segment := range segments {
		next, ok := node[segment].(map[string]any)
		if !ok {
			return nil
		}
		node = next
	}
	return node
}

// enumMembers returns the members of enum, the value of an enum keyword, in
// whatever slice type the schema holds it: the reflector writes []any, and an
// override stores the value it is given ([]int, []int64, []string), which the
// guard reads alike. It returns false for a value that is no list.
func enumMembers(enum any) ([]any, bool) {
	rv := reflect.ValueOf(enum)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	members := make([]any, rv.Len())
	for i := range members {
		members[i] = rv.Index(i).Interface()
	}
	return members, true
}

// valueOutsideEnum returns a value enum does not hold, of the kind its
// members are: one above the largest number for an enum of numbers, of any
// Go numeric kind, and a word for any other. The members are compared as
// floats, which holds every level the catalog states exactly.
func valueOutsideEnum(enum []any) any {
	largest, numeric := 0.0, false
	for _, member := range enum {
		if member == nil {
			continue
		}
		rv := reflect.ValueOf(member)
		switch {
		case rv.CanInt():
			largest, numeric = max(largest, float64(rv.Int())), true
		case rv.CanUint():
			largest, numeric = max(largest, float64(rv.Uint())), true
		case rv.CanFloat():
			largest, numeric = max(largest, rv.Float()), true
		default:
			return "not-one-of-them"
		}
	}
	if !numeric {
		return "not-one-of-them"
	}
	return int(largest) + 1
}

// paramReaching returns the params that put value where segments lead, a
// property of an object or the item of a list at each step, and false for a
// path through any other keyword.
func paramReaching(segments []string, value any) (map[string]any, bool) {
	built, ok := valueReaching(segments, value)
	params, isObject := built.(map[string]any)
	return params, ok && isObject
}

// valueReaching builds the value that puts value where segments lead.
func valueReaching(segments []string, value any) (any, bool) {
	switch {
	case len(segments) == 0:
		return value, true
	case segments[0] == "properties" && len(segments) >= 2:
		inner, ok := valueReaching(segments[2:], value)
		return map[string]any{segments[1]: inner}, ok
	case segments[0] == "items":
		inner, ok := valueReaching(segments[1:], value)
		return []any{inner}, ok
	}
	return nil, false
}

// TestUnservableEnum_LargeObject_IsRefusedWithoutEchoingIt sends an object of
// four megabytes, the size a request body may reach, where
// project.member_add takes an access level, through the action's catalog
// handler, as the dynamic and meta surfaces do without checking its type, and
// requires the enum guard's refusal to name the parameter and the kind of
// what was sent and to repeat none of it, so neither the model nor the log
// line of the call is handed the value back.
func TestUnservableEnum_LargeObject_IsRefusedWithoutEchoingIt(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	action, ok := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).Action("project.member_add")
	if !ok {
		t.Fatal("the catalog holds no project.member_add")
	}
	padding := strings.Repeat("x", 4<<20)
	_, err := action.Route.Handler(context.Background(), map[string]any{
		"project_id":   "42",
		"user_id":      7,
		"access_level": map[string]any{"padding": padding},
	})
	if _, validation := errors.AsType[*toolutil.ParamValidationError](err); !validation || !strings.Contains(err.Error(), "access_level is an object, "+enumGuardRefusal) {
		t.Fatalf("project.member_add with an object for access_level error = %.300q (%T), want the enum guard's refusal naming it an object", err, err)
	}
	if size := len(err.Error()); size > 1024 {
		t.Errorf("the refusal is %d bytes long, want the object left out of it", size)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("project.member_add sent %d request(s) before refusing, want none", got)
	}
}

// TestUnservableEnum_SafeMode_IsRefusedOnEverySurfaceBeforeThePreview drives
// writes the catalog states an integer set for, under safe mode, through the
// dynamic execute, the meta handler and the individual tool, and requires a
// value outside the set to be refused in the enum guard's words while a value
// in it is previewed. Safe mode answers with a preview in place of the route's
// handler, which is where the guard sits, so each dispatcher asks the guard's
// question first; without that the preview said a call would run that the
// handler refuses. Nothing is sent to GitLab either way.
func TestUnservableEnum_SafeMode_IsRefusedOnEverySurfaceBeforeThePreview(t *testing.T) {
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	previewed := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Ultimate}).WithSafeModePreviews()
	registry := dynamictools.NewRegistryFromCatalog(previewed)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test", Arguments: json.RawMessage(`{}`)}}
	for _, tc := range []struct {
		name    string
		id      actioncatalog.ActionID
		params  map[string]any
		refused string
	}{
		{"a group access outside the set", "project.share_with_group", map[string]any{"project_id": "42", "group_id": 7, "group_access": 99}, "group_access is 99, " + enumGuardRefusal},
		{"a group access in the set", "project.share_with_group", map[string]any{"project_id": "42", "group_id": 7, "group_access": 30}, ""},
		{"a null target level", "admin.broadcast_message_create", map[string]any{"message": "maintenance", "target_access_levels": []any{30, nil}}, "target_access_levels[1] is null, " + enumGuardRefusal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action, ok := previewed.Action(tc.id)
			if !ok {
				t.Fatalf("the catalog holds no %s", tc.id)
			}
			group, ok := previewed.Group(action.ToolName)
			if !ok {
				t.Fatalf("the catalog holds no group %s", action.ToolName)
			}
			meta := toolutil.MakeMetaHandler(action.ToolName, group.ActionMap(), nil)
			individual := individualCatalogHandler(action.IndividualTool.Name, action, markdownForResult, IndividualCatalogRegisterOptions{SafeMode: true})
			surfaces := map[string]func() (*mcp.CallToolResult, error){
				"dynamic": func() (*mcp.CallToolResult, error) {
					result, _, err := registry.Execute(context.Background(), req, dynamictools.ExecuteInput{Action: string(tc.id), Params: maps.Clone(tc.params)})
					return result, err
				},
				"meta": func() (*mcp.CallToolResult, error) {
					result, _, err := meta(context.Background(), req, toolutil.MetaToolInput{Action: action.Name, Params: maps.Clone(tc.params)})
					return result, err
				},
				"individual": func() (*mcp.CallToolResult, error) {
					result, _, err := individual(context.Background(), req, maps.Clone(tc.params))
					return result, err
				},
			}
			for _, surface := range slices.Sorted(maps.Keys(surfaces)) {
				t.Run(surface, func(t *testing.T) {
					requests.Store(0)
					result, err := surfaces[surface]()
					assertSafeModeEnumAnswer(t, result, err, tc.refused)
					if got := requests.Load(); got != 0 {
						t.Errorf("call sent %d request(s), want none", got)
					}
				})
			}
		})
	}
}

// assertSafeModeEnumAnswer requires result to be the refusal that carries
// refused, or the safe-mode preview when refused is empty. The individual
// tool answers a preview as a tool error and the meta handler renders it as
// JSON when given no formatter, so a preview is told by its blocked status.
func assertSafeModeEnumAnswer(t *testing.T, result *mcp.CallToolResult, err error, refused string) {
	t.Helper()
	if err != nil || result == nil || len(result.Content) == 0 {
		t.Fatalf("call = (%+v, %v), want a result", result, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if refused != "" {
		if !result.IsError || !strings.Contains(text, refused) {
			t.Errorf("call = %q (IsError %t), want the refusal %q", text, result.IsError, refused)
		}
		return
	}
	if !strings.Contains(strings.ToLower(text), "blocked") || strings.Contains(text, enumGuardRefusal) {
		t.Errorf("call = %q (IsError %t), want the safe-mode preview", text, result.IsError)
	}
}

// membershipLevelLabels is the role GitLab's Gitlab::Access names for each
// membership access level, read at v19.5.0-ee. Planner and Security Manager
// are in Gitlab::Access.options on Community Edition too, so neither label
// carries a tier.
var membershipLevelLabels = map[int]string{
	5: "Minimal access", 10: "Guest", 15: "Planner", 20: "Reporter",
	25: "Security Manager", 30: "Developer", 40: "Maintainer", 50: "Owner",
}

// membershipLevels is a set of membership access levels a family of GitLab
// routes accepts, read from v19.5.0-ee, and the level of it, when there is
// one, that the routes accept only on a top-level group with a license that
// includes it, which a description offering it has to say.
type membershipLevels struct {
	levels      []int
	conditional int
}

// The sets GitLab accepts at v19.5.0-ee, independent of the code under test.
var (
	// every role from Guest to Owner: Gitlab::Access.all_values, which every
	// min_access_level and shared_min_access_level filter declares as its
	// values, which a project member, invitation, share and access request
	// approval are validated against, and which a project or group access
	// token's access_level declares (options_with_owner).
	membershipEveryRole = membershipLevels{levels: []int{10, 15, 20, 25, 30, 40, 50}}
	// a group grants Minimal access as well, only on a top-level group whose
	// license includes the role (EE GroupMember#access_level_inclusion).
	membershipGroupLevels = membershipLevels{levels: []int{5, 10, 15, 20, 25, 30, 40, 50}, conditional: 5}
	// an LDAP group link takes Minimal access on any group
	// (values_with_minimal_access, and no model check beside it).
	membershipLDAPLevels = membershipLevels{levels: []int{5, 10, 15, 20, 25, 30, 40, 50}}
	// a broadcast message targets System::BroadcastMessage::
	// ALLOWED_TARGET_ACCESS_LEVELS, which has no Security Manager.
	membershipBroadcastLevels = membershipLevels{levels: []int{10, 15, 20, 30, 40, 50}}
	// a custom role extends what the model's options_for_custom_roles hold,
	// which the route declares from 19.7 on: Minimal access, and no Owner.
	membershipCustomRoleLevels = membershipLevels{levels: []int{5, 10, 15, 20, 25, 30, 40}}
)

// membershipLevelParamNames are the names GitLab gives a parameter that takes
// a membership access level. A property of one of these names whose type is
// not an integer or a list of integers is something else (a runner's
// access_level is ref_protected or not_protected) and is not judged.
var membershipLevelParamNames = []string{
	"access_level", "group_access", "min_access_level", "shared_min_access_level",
	"base_access_level", "target_access_levels",
}

// membershipLevelParams is which set each action's membership level
// parameter is held to. An action publishing such a parameter that is not
// here fails, and so does an entry no action publishes any more.
var membershipLevelParams = map[string]map[string]membershipLevels{
	"project.list":                 {"min_access_level": membershipEveryRole},
	"project.list_forks":           {"min_access_level": membershipEveryRole},
	"project.list_groups":          {"shared_min_access_level": membershipEveryRole},
	"project.list_invited_groups":  {"min_access_level": membershipEveryRole},
	"project.list_user_projects":   {"min_access_level": membershipEveryRole},
	"project.list_user_starred":    {"min_access_level": membershipEveryRole},
	"group.list":                   {"min_access_level": membershipEveryRole},
	"group.subgroups":              {"min_access_level": membershipEveryRole},
	"group.subgroup_direct_list":   {"min_access_level": membershipEveryRole},
	"group.projects":               {"min_access_level": membershipEveryRole},
	"group.shared_projects":        {"min_access_level": membershipEveryRole},
	"group.shared_with":            {"min_access_level": membershipEveryRole},
	"group.invited_groups":         {"min_access_level": membershipEveryRole},
	"project.member_add":           {"access_level": membershipEveryRole},
	"project.member_edit":          {"access_level": membershipEveryRole},
	"project.share_with_group":     {"group_access": membershipEveryRole},
	"access.invite_project":        {"access_level": membershipEveryRole},
	"access.invite_update_project": {"access_level": membershipEveryRole},
	// Changing a group's pending invitation declares Gitlab::Access.all_values
	// (lib/api/invitations.rb), without the Minimal access inviting takes.
	"access.invite_update_group":     {"access_level": membershipEveryRole},
	"access.approve_project":         {"access_level": membershipEveryRole},
	"group.group_member_add":         {"access_level": membershipGroupLevels},
	"group.group_member_edit":        {"access_level": membershipGroupLevels},
	"group.group_member_share":       {"group_access": membershipGroupLevels},
	"group.share_with_group":         {"group_access": membershipGroupLevels},
	"group.saml_link_add":            {"access_level": membershipGroupLevels},
	"access.invite_group":            {"access_level": membershipGroupLevels},
	"access.approve_group":           {"access_level": membershipGroupLevels},
	"group.ldap_link_add":            {"group_access": membershipLDAPLevels},
	"access.token_project_create":    {"access_level": membershipEveryRole},
	"access.token_group_create":      {"access_level": membershipEveryRole},
	"admin.broadcast_message_create": {"target_access_levels": membershipBroadcastLevels},
	"admin.broadcast_message_update": {"target_access_levels": membershipBroadcastLevels},
	"member_role.create_instance":    {"base_access_level": membershipCustomRoleLevels},
	"member_role.create_group":       {"base_access_level": membershipCustomRoleLevels},

	// The token's associations filter like the project and group listings.
	"access.token_personal_self_associations": {"min_access_level": membershipEveryRole},
}

// TestBuildActionCatalog_MembershipAccessLevels_OfferOnlyWhatTheRouteAccepts
// holds every membership access level parameter of the Ultimate catalog to
// the levels its GitLab route accepts (issue 1280): its enum is that set, its
// description names each level of it as N=Role and no other, a level the
// route accepts only on a top-level group says so, and Planner and Security
// Manager carry no tier, since Community Edition grants both.
//
// Before it, the schemas offered 0, which no route accepts, 5 on a project,
// where no edition accepts it, 60 on filters and on the group member update,
// which refuse it, and an approval answered 0 by granting Developer.
func TestBuildActionCatalog_MembershipAccessLevels_OfferOnlyWhatTheRouteAccepts(t *testing.T) {
	catalog := mustBuildActionCatalog(t, UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	catalog, err := dynamictools.AddStandaloneCatalog(catalog, UnboundClient(false), dynamictools.StandaloneOptions{})
	if err != nil {
		t.Fatalf("AddStandaloneCatalog() error = %v", err)
	}
	judged := map[string]bool{}
	for _, action := range catalog.Actions() {
		props, _ := action.Route.InputSchema["properties"].(map[string]any)
		for _, name := range membershipLevelParamNames {
			prop, ok := props[name].(map[string]any)
			if !ok || !membershipLevelProperty(prop) {
				continue
			}
			want, mapped := membershipLevelParams[string(action.ID)][name]
			if !mapped {
				t.Errorf("%s publishes %s, which this test holds to no set: name the levels its GitLab route accepts in membershipLevelParams", action.ID, name)
				continue
			}
			judged[string(action.ID)+" "+name] = true
			t.Run(string(action.ID)+"/"+name, func(t *testing.T) {
				for _, problem := range membershipLevelProblems(prop, want) {
					t.Error(problem)
				}
			})
		}
	}
	for id, params := range membershipLevelParams {
		for name := range params {
			if !judged[id+" "+name] {
				t.Errorf("membershipLevelParams names %s %s, which no action of the catalog publishes as a membership level", id, name)
			}
		}
	}
}

// membershipLevelProperty reports whether a property takes an integer, or a
// list of integers, which is what a membership access level is.
func membershipLevelProperty(prop map[string]any) bool {
	if items, ok := prop["items"].(map[string]any); ok && schemaTypeIncludes(prop["type"], "array") {
		return schemaTypeIncludes(items["type"], "integer")
	}
	return schemaTypeIncludes(prop["type"], "integer")
}

// schemaTypeIncludes reports whether a JSON Schema type, a name or a list of
// names, includes want.
func schemaTypeIncludes(typ any, want string) bool {
	switch v := typ.(type) {
	case string:
		return v == want
	case []any:
		return slices.Contains(v, any(want))
	case []string:
		return slices.Contains(v, want)
	}
	return false
}

var (
	// membershipLevelChoice is one level a description offers, as N=Role.
	membershipLevelChoice = regexp.MustCompile(`\b(\d+)=([A-Za-z][A-Za-z ]*[A-Za-z])`)
	// membershipLevelTiered is Planner or Security Manager labeled with a
	// tier, which GitLab grants on every tier.
	membershipLevelTiered = regexp.MustCompile(`\b(15=Planner|25=Security Manager)\s*\(\s*(Premium|Ultimate)`)
)

// membershipLevelProblems says what is wrong with one property against the
// set its route accepts: an enum other than the set, a level offered in the
// description outside it or with the wrong role, a level of it the
// description leaves out, a tier on Planner or Security Manager, and a level
// accepted only on a top-level group offered without saying so.
func membershipLevelProblems(prop map[string]any, want membershipLevels) []string {
	var problems []string
	enumOf := prop
	if items, ok := prop["items"].(map[string]any); ok {
		enumOf = items
	}
	if got := schemaIntegers(enumOf["enum"]); !slices.Equal(got, want.levels) {
		problems = append(problems, fmt.Sprintf("enum = %v, want %v", got, want.levels))
	}
	desc, _ := prop["description"].(string)
	offered := map[int]bool{}
	for _, match := range membershipLevelChoice.FindAllStringSubmatch(desc, -1) {
		level, _ := strconv.Atoi(match[1])
		offered[level] = true
		if !slices.Contains(want.levels, level) {
			problems = append(problems, fmt.Sprintf("the description offers %s, which the route refuses: %q", match[0], desc))
			continue
		}
		if match[2] != membershipLevelLabels[level] {
			problems = append(problems, fmt.Sprintf("the description calls %d %q, want %q: %q", level, match[2], membershipLevelLabels[level], desc))
		}
	}
	for _, level := range want.levels {
		if !offered[level] {
			problems = append(problems, fmt.Sprintf("the description does not offer %d=%s, which the route accepts: %q", level, membershipLevelLabels[level], desc))
		}
	}
	if tiered := membershipLevelTiered.FindString(desc); tiered != "" {
		problems = append(problems, fmt.Sprintf("the description puts a tier on %q, which every tier grants: %q", tiered, desc))
	}
	if want.conditional != 0 && !strings.Contains(desc, "top-level group") {
		problems = append(problems, fmt.Sprintf("the description offers %d without saying it is granted only on a top-level group: %q", want.conditional, desc))
	}
	return problems
}

// schemaIntegers reads an enum as the integers it lists, in order, whether it
// was built in Go or decoded from JSON.
func schemaIntegers(enum any) []int {
	values, _ := enum.([]any)
	out := make([]int, 0, len(values))
	for _, value := range values {
		switch v := value.(type) {
		case int:
			out = append(out, v)
		case int64:
			out = append(out, int(v))
		case float64:
			out = append(out, int(v))
		}
	}
	return out
}

// boardWriteRecorder is an instance that records every board write it is sent,
// method, path and body, and answers it with a board's id and name.
type boardWriteRecorder struct {
	mu   sync.Mutex
	sent []string
}

// handler records the request and answers with the board it updated.
func (r *boardWriteRecorder) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body := make([]byte, 4096)
		n, _ := req.Body.Read(body)
		r.mu.Lock()
		r.sent = append(r.sent, req.Method+" "+req.URL.Path+" "+string(body[:n]))
		r.mu.Unlock()
		testutil.RespondJSON(w, http.StatusOK, `{"id":7,"name":"x","project":{"id":42}}`)
	})
}

// updates is what the instance was sent so far.
func (r *boardWriteRecorder) updates() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sent)
}

// TestBuildActionCatalog_TierPrunedParam_IsRefusedWithItsTierAndNeverSent pins
// issue 1239 at the meta dispatcher, the one surface the param still reached
// GitLab through: on a Free catalog, a new board list sending the Premium
// assignee_id is refused with the tier it needs and the tier the session was
// built for before anything is sent, a call spelling a served param by an
// alias the handler accepts is sent, and on a Premium catalog assignee_id is
// served and sent.
func TestBuildActionCatalog_TierPrunedParam_IsRefusedWithItsTierAndNeverSent(t *testing.T) {
	call := func(t *testing.T, tier edition.Tier, params map[string]any) (string, []string) {
		t.Helper()
		recorder := &boardWriteRecorder{}
		catalog, err := BuildActionCatalog(testutil.NewTestClient(t, recorder.handler(t)), ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
		if err != nil {
			t.Fatalf("BuildActionCatalog(%s) error = %v", tier, err)
		}
		group, ok := catalog.Group("gitlab_project")
		if !ok {
			t.Fatal("the catalog holds no gitlab_project group")
		}
		handler := toolutil.MakeMetaHandler("gitlab_project", group.ActionMap(), nil)
		ctx := toolutil.WithSessionTier(t.Context(), edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise})
		result, _, callErr := handler(ctx, &mcp.CallToolRequest{}, toolutil.MetaToolInput{Action: "board_list_create", Params: params})
		if callErr != nil || result == nil || len(result.Content) == 0 {
			t.Fatalf("board_list_create = %+v, %v", result, callErr)
		}
		text, _ := result.Content[0].(*mcp.TextContent)
		return text.Text, recorder.updates()
	}

	t.Run("a Premium param at a pinned Free tier", func(t *testing.T) {
		text, sent := call(t, edition.Free, map[string]any{"project_id": "42", "board_id": 7, "label_id": 3, "assignee_id": 5})
		const want = `gitlab_project/board_list_create: param "assignee_id" needs GitLab Premium or Ultimate, and this deployment is configured for GitLab Free, so the action's schema at this tier leaves it out and nothing was sent. If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier. Send the call without it to run the action at this tier.`
		if text != want {
			t.Errorf("board_list_create text = %q, want %q", text, want)
		}
		if len(sent) != 0 {
			t.Errorf("the instance was sent %v, want nothing", sent)
		}
	})
	t.Run("an alias of a served param at Free", func(t *testing.T) {
		_, sent := call(t, edition.Free, map[string]any{"project_path": "42", "board_id": 7, "label_id": 3})
		if len(sent) != 1 || !strings.HasPrefix(sent[0], "POST /api/v4/projects/42/boards/7/lists") {
			t.Errorf("the instance was sent %v, want the new list", sent)
		}
	})
	t.Run("the Premium param at Premium", func(t *testing.T) {
		_, sent := call(t, edition.Premium, map[string]any{"project_id": "42", "board_id": 7, "assignee_id": 5})
		if len(sent) != 1 || !strings.Contains(sent[0], `"assignee_id":5`) {
			t.Errorf("the instance was sent %v, want the new list carrying assignee_id", sent)
		}
	})
}

// nestedRequiredParams lists the members a schema requires of the objects
// below its root, and of the entries of its lists, each by its names from the
// root down.
func nestedRequiredParams(schema map[string]any, prefix []string) []presenceField {
	properties := asMap(schema["properties"])
	required := schemaNames(schema["required"])
	var fields []presenceField
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		property := asMap(properties[name])
		path := append(slices.Clone(prefix), name)
		if len(prefix) > 0 && slices.Contains(required, name) {
			fields = append(fields, presenceField{path: path, schema: property})
		}
		fields = append(fields, nestedRequiredParams(entrySchema(property), path)...)
	}
	return fields
}

// nestedParamPath spells the path of a member as a refusal names it, with
// index after each list it goes through.
func nestedParamPath(schema map[string]any, path []string, index string) string {
	var spelled strings.Builder
	for depth, name := range path {
		property := asMap(asMap(schema["properties"])[name])
		if depth > 0 {
			spelled.WriteString(".")
		}
		spelled.WriteString(name)
		if depth < len(path)-1 && schemaTypeName(property) == "array" {
			spelled.WriteString(index)
		}
		schema = entrySchema(property)
	}
	return spelled.String()
}

// nestedParamCatalogs returns the self-managed catalog and GitLab.com's at a
// tier, on clients that count every request in requests and answer none.
func nestedParamCatalogs(t *testing.T, tier edition.Tier, requests *atomic.Int64) []*actioncatalog.Catalog {
	t.Helper()
	selfManaged := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	dotCom := newGitLabDotComClient(t)
	dotCom.GL().HTTPClient().Transport = refusingTransport{requests: requests}
	return []*actioncatalog.Catalog{
		mustBuildActionCatalog(t, selfManaged, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true}),
		mustBuildActionCatalog(t, dotCom, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true}),
	}
}

// dispatchBothWays calls an action with params through the meta dispatcher of
// its group and through the dynamic one, registry, and returns the text of
// each answer that is a refusal.
func dispatchBothWays(t *testing.T, catalog *actioncatalog.Catalog, registry *dynamictools.Registry, action actioncatalog.Action, params map[string]any) map[string]string {
	t.Helper()
	group, ok := catalog.Group(action.ToolName)
	if !ok {
		t.Fatalf("the catalog holds no group %s", action.ToolName)
	}
	meta, _, metaErr := toolutil.MakeMetaHandler(action.ToolName, group.ActionMap(), nil)(t.Context(), &mcp.CallToolRequest{}, toolutil.MetaToolInput{Action: action.Name, Params: maps.Clone(params)})
	execute, _, executeErr := registry.Execute(t.Context(), nil, dynamictools.ExecuteInput{Action: string(action.ID), Params: maps.Clone(params)})
	if metaErr != nil || executeErr != nil {
		t.Fatalf("%s = %v and %v, want an answer from each dispatcher", action.ID, metaErr, executeErr)
	}
	answers := map[string]string{}
	for name, result := range map[string]*mcp.CallToolResult{"meta": meta, "dynamic": execute} {
		if result.IsError {
			text, _ := result.Content[0].(*mcp.TextContent)
			answers[name] = text.Text
		}
	}
	return answers
}

// TestEveryNestedRequiredParam_IsRefusedOrExempt drives every member the
// catalog requires below the root of an input, in the self-managed catalog
// and in GitLab.com's, and requires that a call leaving it out is refused by
// its whole path, on both dispatchers and with nothing sent, unless an
// exemption lets it through, and that every exemption answers one of them.
//
// It also holds what the check must not refuse, for each of them: the member
// at its zero, a text at null, the object or list that holds it left null,
// empty, or written as JSON in a text, which stay the handler's to judge.
func TestEveryNestedRequiredParam_IsRefusedOrExempt(t *testing.T) {
	var requests atomic.Int64
	var exempt []string
	driven := map[actioncatalog.ActionID]bool{}
	for _, catalog := range nestedParamCatalogs(t, edition.Ultimate, &requests) {
		registry := dynamictools.NewRegistryFromCatalog(catalog)
		for _, action := range catalog.Actions() {
			fields := nestedRequiredParams(action.Route.InputSchema, nil)
			if len(fields) == 0 || driven[action.ID] {
				continue
			}
			driven[action.ID] = true
			exempt = append(exempt, exemptMembers(action, fields)...)
			t.Run(string(action.ID), func(t *testing.T) {
				for _, field := range fields {
					t.Run(strings.Join(field.path, "."), func(t *testing.T) {
						dispatch := func(params map[string]any) map[string]string {
							requests.Store(0)
							return dispatchBothWays(t, catalog, registry, action, params)
						}
						assertNestedRequired(t, action, field, dispatch)
						if got := requests.Load(); got != 0 {
							t.Errorf("the dispatchers sent %d request(s), want none", got)
						}
					})
				}
			})
		}
	}
	slices.Sort(exempt)
	if want := toolutil.NestedParamsTakenMissing(); !slices.Equal(exempt, want) {
		t.Errorf("the exemptions that answer a required member are %v, want every one of %v", exempt, want)
	}
	undriven := slices.DeleteFunc([]actioncatalog.ActionID{"issue.work_item_list", "job.play", "pipeline.create", "admin.bulk_import_start"},
		func(id actioncatalog.ActionID) bool { return driven[id] })
	if len(undriven) > 0 {
		t.Errorf("%v were not driven, want their nested required members judged", undriven)
	}
}

// TestReleaseLinkCreateBatch_AnIncompleteLink_CreatesTheOthersOnBothDispatchers
// verifies the one action whose handler judges each entry of a list by itself
// keeps doing so behind the check of the nested members: a batch with a
// complete link and one without its url, or without its name, creates the
// first and names the second among the failed, through the meta dispatcher and
// the dynamic one, and a batch with no complete link is refused by the handler
// with nothing sent.
func TestReleaseLinkCreateBatch_AnIncompleteLink_CreatesTheOthersOnBothDispatchers(t *testing.T) {
	var created atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v4/projects/42/releases/v1/assets/links" {
			t.Errorf("GitLab was sent %s %s, want links created alone", r.Method, r.URL.Path)
		}
		created.Add(1)
		testutil.RespondJSON(w, http.StatusCreated, `{"id":10,"name":"docs","url":"https://example.com/docs","link_type":"other"}`)
	}))
	catalog := mustBuildActionCatalog(t, client, ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	registry := dynamictools.NewRegistryFromCatalog(catalog)
	group, ok := catalog.Group("gitlab_release")
	if !ok {
		t.Fatal("the catalog holds no gitlab_release")
	}
	dispatchers := map[string]func(map[string]any) (*mcp.CallToolResult, any, error){
		"meta": func(params map[string]any) (*mcp.CallToolResult, any, error) {
			return toolutil.MakeMetaHandler("gitlab_release", group.ActionMap(), nil)(t.Context(), &mcp.CallToolRequest{}, toolutil.MetaToolInput{Action: "link_create_batch", Params: params})
		},
		"dynamic": func(params map[string]any) (*mcp.CallToolResult, any, error) {
			return registry.Execute(t.Context(), nil, dynamictools.ExecuteInput{Action: "release.link_create_batch", Params: params})
		},
	}
	complete := map[string]any{"name": "docs", "url": "https://example.com/docs"}
	for _, tc := range []struct {
		name  string
		links []any
		sent  int64
		want  string
	}{
		{"without its url", []any{complete, map[string]any{"name": "x"}}, 1, "link[1]: name and url are required"},
		{"without its name", []any{complete, map[string]any{"url": "https://example.com/x"}}, 1, "link[1]: name and url are required"},
		{"beside no complete one", []any{map[string]any{"name": "x"}}, 0, "no entry of links has both a name and a url"},
	} {
		for name, dispatch := range dispatchers {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				created.Store(0)
				result, output, refusal := dispatch(map[string]any{"project_id": "42", "tag_name": "v1", "links": tc.links})
				written, err := json.Marshal([]any{result, output})
				if err != nil {
					t.Fatalf("write the answer: %v", err)
				}
				answer := fmt.Sprintf("%s, error %v", written, refusal)
				if got := created.Load(); got != tc.sent || !strings.Contains(answer, tc.want) || (refusal == nil) != (tc.sent > 0) {
					t.Errorf("answer = %s with %d link(s) created, want %q and %d", answer, got, tc.want, tc.sent)
				}
			})
		}
	}
}

// exemptMembers returns, of the fields an action requires below the root,
// those a call may leave out all the same, as the exemptions name them.
func exemptMembers(action actioncatalog.Action, fields []presenceField) []string {
	var exempt []string
	for _, field := range fields {
		pattern := string(action.ID) + " " + nestedParamPath(action.Route.InputSchema, field.path, "[]")
		if slices.Contains(toolutil.NestedParamsTakenMissing(), pattern) {
			exempt = append(exempt, pattern)
		}
	}
	return exempt
}

// assertNestedRequired judges one member field requires of an action's input:
// left out and null, it is refused by its path or exempt, and everything a
// call may send in its place, or in place of what holds it, is let through.
func assertNestedRequired(t *testing.T, action actioncatalog.Action, field presenceField, dispatch func(map[string]any) map[string]string) {
	t.Helper()
	schema := action.Route.InputSchema
	path := nestedParamPath(schema, field.path, "[0]")
	exempt := len(exemptMembers(action, []presenceField{field})) > 0
	base := alternativeBases(schema, probedFile)[0]
	refusal := func(params map[string]any) string {
		result := toolutil.MissingNestedParamsRefusal("call", action.Route, params)
		if result == nil {
			return ""
		}
		text, _ := result.Content[0].(*mcp.TextContent)
		return text.Text
	}
	want := "call: missing required params: " + path + ". Nothing was sent."
	if exempt {
		want = ""
	}

	leftOut := placeParam(schema, base, field.path, nil, false)
	if got := refusal(leftOut); got != want {
		t.Errorf("left out: refusal = %q, want %q", got, want)
	}
	_, closed := field.schema["enum"]
	wantNull := want
	if field.schema["type"] == "string" && !closed {
		wantNull = ""
	}
	if got := refusal(placeParam(schema, base, field.path, nil, true)); got != wantNull {
		t.Errorf("null: refusal = %q, want %q", got, wantNull)
	}
	if !exempt {
		answers := dispatch(leftOut)
		for _, name := range []string{"meta", "dynamic"} {
			if said := strings.TrimPrefix(want, "call: "); !strings.Contains(answers[name], said) {
				t.Errorf("%s: refusal = %q, want it to contain %q", name, answers[name], said)
			}
		}
	}

	holder := field.path[:1]
	whole := placeParam(schema, base, field.path, clearingFill(field.schema, probedFile), true)
	written, err := json.Marshal(whole[holder[0]])
	if err != nil {
		t.Fatalf("write %s as JSON: %v", holder[0], err)
	}
	for name, params := range map[string]map[string]any{
		"given":             whole,
		"its zero":          placeParam(schema, base, field.path, zeroOf(field.schema).value, true),
		"its holder null":   placeParam(schema, base, holder, nil, true),
		"its holder a text": placeParam(schema, base, holder, string(written), true),
		"its holder absent": placeParam(schema, base, holder, nil, false),
	} {
		t.Run(name, func(t *testing.T) {
			if got := refusal(params); got != "" {
				t.Errorf("refusal = %q, want none", got)
			}
		})
	}
}

// schemaPropertyAt returns the property of schema at path, a field's path as
// ActionRoute.TierPruned spells it, and whether there is one. The path of one
// value is there when the property, or each entry of the list it is, takes that
// value, and what comes back is the property.
func schemaPropertyAt(schema map[string]any, path string) (map[string]any, bool) {
	if param, value, isValue := toolutil.CutValuePath(path); isValue {
		property, served := schemaPropertyAt(schema, param)
		closed := property
		if strings.HasSuffix(param, "[]") {
			closed = asMap(property["items"])
		}
		values, _ := closed["enum"].([]any)
		return property, served && slices.ContainsFunc(values, func(member any) bool { return toolutil.SpelledValue(member) == value })
	}
	name, below, nested := strings.Cut(path, ".")
	property, served := asMap(schema["properties"])[strings.TrimSuffix(name, "[]")].(map[string]any)
	if !served || !nested {
		return property, served
	}
	return schemaPropertyAt(entrySchema(property), below)
}

// assertPrunedForGitLabDotComAlone holds what an action leaves out at the
// highest tier: on a self-managed instance what GitLab.com alone has, and
// nothing on GitLab.com.
func assertPrunedForGitLabDotComAlone(t *testing.T, action actioncatalog.Action, selfManaged bool) {
	t.Helper()
	for path, needs := range action.Route.TierPruned {
		if !selfManaged || !strings.HasPrefix(needs, toolutil.NeedsGitLabDotCom) {
			t.Errorf("%s leaves out %s (%s) at the highest tier, want nothing but what GitLab.com alone has", action.ID, path, needs)
		}
	}
}

// TestEveryTierPrunedParam_IsNeitherServedNorSent holds every input field of
// the catalog that asks for a tier, below the root as at it, at every tier
// below that one: the served schema does not offer it, a call that gives it
// is refused by its path on both dispatchers with nothing sent, and a call
// that gives one below the root and says nothing with it is let through, as
// it is one the handler sends nothing more for. A setting of the instance is
// refused whatever it holds, since a null clears it, and the schema that serves
// it need not describe it ([toolutil.ActionRoute.MemberNeeds]). A value of a
// closed list is held to the same by its own path. At the highest tier GitLab.com
// lacks nothing, and another instance only what GitLab.com alone has.
//
// The actions with a paid field below the root, and the ones with a paid value
// in a list, are named, so a tag that stops being read there fails here.
func TestEveryTierPrunedParam_IsNeitherServedNorSent(t *testing.T) {
	var requests atomic.Int64
	served := map[string]map[string]any{}
	for i, catalog := range nestedParamCatalogs(t, edition.Ultimate, &requests) {
		for _, action := range catalog.Actions() {
			served[string(action.ID)] = action.Route.InputSchema
			assertPrunedForGitLabDotComAlone(t, action, i == 0)
		}
	}
	withListedValue := []string{"issue.work_item_get", "issue.work_item_list"}
	for _, tc := range []struct {
		tier   edition.Tier
		nested []string
	}{
		{edition.Free, []string{
			"admin.settings_update", "branch.protect", "branch.update_protected",
			"group.create", "group.update",
			"issue.work_item_create", "issue.work_item_saved_view_create", "issue.work_item_saved_view_update",
			"project.import_from_file", "project.import_from_s3", "project.import_from_url",
			"tag.protect",
		}},
		{edition.Premium, []string{
			"admin.settings_update",
			"branch.protect", "branch.update_protected",
			"group.create", "group.protected_branch_protect", "group.protected_branch_update", "group.update",
			"issue.work_item_saved_view_create", "issue.work_item_saved_view_update",
			"project.import_from_file", "project.import_from_s3", "project.import_from_url",
		}},
	} {
		t.Run(tc.tier.String(), func(t *testing.T) {
			params := tierPrunedParams(nestedParamCatalogs(t, tc.tier, &requests))
			for _, param := range params {
				id := string(param.action.ID)
				t.Run(id+"/"+param.path, func(t *testing.T) {
					requests.Store(0)
					assertTierPruned(t, param.action, served[id], param.path, func(params map[string]any) map[string]string {
						return dispatchBothWays(t, param.catalog, param.registry, param.action, params)
					})
					if got := requests.Load(); got != 0 {
						t.Errorf("the dispatchers sent %d request(s), want none", got)
					}
				})
			}
			if got := actionsPruning(params, "."); !slices.Equal(got, tc.nested) {
				t.Errorf("the actions with a field pruned below the root are %v, want %v", got, tc.nested)
			}
			if got := actionsPruning(params, toolutil.ListValuePath("", "")); !slices.Equal(got, withListedValue) {
				t.Errorf("the actions with a value pruned from a list are %v, want %v", got, withListedValue)
			}
		})
	}
}

// TestProtectedRefWrites_AParamTheInstanceLacks_SaysWhatToSendInstead holds the
// writes of a protected branch or tag rule, on each build and tier: the
// refusal of every param one leaves out ends with what the call sends instead
// and never with the call without it, since a rule that names nobody lets
// Maintainers. A param of who may push, merge or create, where the action has
// one that names the role on any instance, is answered with that one.
func TestProtectedRefWrites_AParamTheInstanceLacks_SaysWhatToSendInstead(t *testing.T) {
	answered, declared := map[string]bool{}, map[string]bool{}
	for _, tier := range []edition.Tier{edition.Free, edition.Premium} {
		for _, build := range []edition.Build{edition.BuildUnknown, edition.BuildCommunity, edition.BuildEnterprise} {
			served := edition.Served{Tier: tier, Build: build}
			t.Run(tier.String()+"/"+build.String(), func(t *testing.T) {
				catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: tier, Build: build, IncludeMCP: true})
				for _, id := range []actioncatalog.ActionID{
					"branch.protect", "branch.update_protected", "tag.protect",
					"group.protected_branch_protect", "group.protected_branch_update",
				} {
					// A group's rules are Premium, so Free has no such action.
					action, _ := catalog.Action(id)
					for root := range action.Route.InsteadOfPruned {
						declared[string(id)+" "+root] = true
					}
					for path := range action.Route.TierPruned {
						answered[string(id)+" "+strings.TrimSuffix(strings.SplitN(path, ".", 2)[0], "[]")] = true
						t.Run(string(id)+"/"+path, func(t *testing.T) { assertAnotherWay(t, action, path, served) })
					}
				}
			})
		}
	}
	if !maps.Equal(answered, declared) {
		t.Errorf("the params left out are %v, and the answers declared are %v", slices.Sorted(maps.Keys(answered)), slices.Sorted(maps.Keys(declared)))
	}
}

// assertAnotherWay judges the refusal of the field at path, which a session
// served as served does not offer on action.
func assertAnotherWay(t *testing.T, action actioncatalog.Action, path string, served edition.Served) {
	t.Helper()
	levelParams := map[string]string{
		"branch.protect allowed_to_push":  "push_access_level",
		"branch.protect allowed_to_merge": "merge_access_level",
		"tag.protect allowed_to_create":   "create_access_level",
	}
	root := strings.TrimSuffix(strings.SplitN(path, ".", 2)[0], "[]")
	refusal := toolutil.TierPrunedParamsRefusal(string(action.ID), action.Route, []string{path}, served, true)
	text, _ := refusal.Content[0].(*mcp.TextContent)
	if strings.Contains(text.Text, "Send the call without") || !strings.HasSuffix(text.Text, action.Route.InsteadOfPruned[root]) {
		t.Errorf("the refusal advises the call without the param:\n%s", text.Text)
	}
	if want := levelParams[string(action.ID)+" "+root]; !strings.Contains(text.Text, want) {
		t.Errorf("the refusal does not name %s:\n%s", want, text.Text)
	}
	// Who may unprotect without the param is not for the refusal to say: the
	// rule there may already limit it, and the call may limit it another way.
	if strings.Contains(root, "unprotect") && strings.Contains(text.Text, "every Maintainer") {
		t.Errorf("the refusal says who may unprotect without the param:\n%s", text.Text)
	}
}

// tierPrunedParam is one field an action of a catalog left out for its tier,
// with the dynamic registry of that catalog.
type tierPrunedParam struct {
	catalog  *actioncatalog.Catalog
	registry *dynamictools.Registry
	action   actioncatalog.Action
	path     string
}

// tierPrunedParams returns every field the actions of catalogs leave out for
// their tier, once each, but for project.update's confirm: it answers a
// question the server asks at a paid tier, and no dispatcher reads it as a
// param.
func tierPrunedParams(catalogs []*actioncatalog.Catalog) []tierPrunedParam {
	var params []tierPrunedParam
	seen := map[string]bool{}
	for _, catalog := range catalogs {
		registry := dynamictools.NewRegistryFromCatalog(catalog)
		for _, action := range catalog.Actions() {
			for path := range action.Route.TierPruned {
				key := string(action.ID) + " " + path
				if seen[key] || path == "confirm" {
					continue
				}
				seen[key] = true
				params = append(params, tierPrunedParam{catalog: catalog, registry: registry, action: action, path: path})
			}
		}
	}
	return params
}

// actionsPruning lists the actions that leave out a field whose path holds
// mark, once each and in order.
func actionsPruning(params []tierPrunedParam, mark string) []string {
	var ids []string
	for _, param := range params {
		if strings.Contains(param.path, mark) {
			ids = append(ids, string(param.action.ID))
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// assertTierPruned judges one field an action's tier leaves out, at path,
// against whole, the schema the highest tier serves.
func assertTierPruned(t *testing.T, action actioncatalog.Action, whole map[string]any, path string, dispatch func(map[string]any) map[string]string) {
	t.Helper()
	property, known := schemaPropertyAt(whole, path)
	_, member := action.Route.MemberNeeds[path]
	switch {
	case !known && !member:
		t.Fatalf("no tier serves %s", path)
	case !known:
		property = map[string]any{"type": "boolean"}
	}
	if _, offered := schemaPropertyAt(action.Route.InputSchema, path); offered {
		t.Errorf("the schema of this tier offers %s", path)
	}
	fill := clearingFill(property, probedFile)
	place, value, isValue := toolutil.CutValuePath(path)
	if isValue {
		fill = value
		if number, err := strconv.ParseFloat(value, 64); err == nil {
			fill = number
		}
		if strings.HasSuffix(place, "[]") {
			fill = []any{fill}
		}
	}
	names := strings.Split(strings.ReplaceAll(place, "[]", ""), ".")
	params := placeParam(whole, alternativeBases(action.Route.InputSchema, probedFile)[0], names, fill, true)
	want := `param "` + strings.ReplaceAll(path, "[]", "[0]") + `" needs GitLab `
	if strings.HasPrefix(action.Route.TierPruned[path], toolutil.NeedsGitLabDotCom) {
		want = strings.TrimSuffix(want, " ") + ".com"
	}
	answers := dispatch(params)
	for _, dispatcher := range []string{"meta", "dynamic"} {
		t.Run(dispatcher, func(t *testing.T) {
			if !strings.Contains(answers[dispatcher], want) {
				t.Errorf("the dispatcher answered %q, want it to say %q", answers[dispatcher], want)
			}
		})
	}
	if len(names) == 1 {
		return
	}
	for name, nothing := range map[string]any{"null": nil, "an empty text": "", "an empty list": []any{}} {
		t.Run(name, func(t *testing.T) {
			empty := placeParam(whole, alternativeBases(action.Route.InputSchema, probedFile)[0], names, nothing, true)
			// A param one value of is left out is served, so a call that gives
			// it nothing is not refused for that value.
			want := member && !isValue
			if got := toolutil.TierPrunedParams(action.Route, empty); (got != nil) != want {
				t.Errorf("refused for %v, want it refused = %t", got, want)
			}
		})
	}
}

// TestBuildActionCatalog_TierPruned_CarriesWhatTheTierLeftOut verifies the
// route carries the fields the catalog pruned at its tier, each with the tier
// it asks for, and nothing at a tier that serves them all.
func TestBuildActionCatalog_TierPruned_CarriesWhatTheTierLeftOut(t *testing.T) {
	for _, tc := range []struct {
		tier edition.Tier
		want string
	}{
		{tier: edition.Free, want: "premium"},
		{tier: edition.Ultimate},
	} {
		t.Run(tc.tier.String(), func(t *testing.T) {
			catalog, err := SharedBaseCatalog(false, ActionCatalogOptions{Tier: tc.tier, Build: edition.BuildEnterprise, IncludeMCP: true})
			if err != nil {
				t.Fatalf("SharedBaseCatalog() error = %v", err)
			}
			action, ok := catalog.Action("project.board_list_create")
			if !ok {
				t.Fatal("the catalog holds no project.board_list_create")
			}
			if got := action.Route.TierPruned["assignee_id"]; got != tc.want {
				t.Errorf("TierPruned[assignee_id] = %q, want %q", got, tc.want)
			}
		})
	}
}

// orderingNoRouteDeclares names, per action, the order_by and sort its input
// stopped offering because no route the action sends declares them, and
// nothing GitLab runs for the route reads them from the raw params (issue
// 1670). Each was read at v19.6.1-ee: the Grape endpoint, its helpers and the
// finder it hands declared_params to.
var orderingNoRouteDeclares = map[string][]string{
	"access.deploy_key_list_all":                   {"order_by", "sort"},
	"access.deploy_key_list_project":               {"order_by", "sort"},
	"access.deploy_key_list_user_project":          {"order_by", "sort"},
	"access.deploy_token_list_group":               {"order_by", "sort"},
	"access.deploy_token_list_project":             {"order_by", "sort"},
	"access.invite_list_group":                     {"order_by", "sort"},
	"access.invite_list_project":                   {"order_by", "sort"},
	"access.request_list_group":                    {"order_by", "sort"},
	"access.request_list_project":                  {"order_by", "sort"},
	"access.token_group_list":                      {"order_by"},
	"access.token_personal_list":                   {"order_by"},
	"access.token_project_list":                    {"order_by"},
	"admin.alert_metric_image_list":                {"order_by", "sort"},
	"admin.application_list":                       {"order_by", "sort"},
	"admin.broadcast_message_list":                 {"order_by", "sort"},
	"admin.bulk_import_entity_list":                {"order_by"},
	"admin.bulk_import_list":                       {"order_by"},
	"admin.cluster_agent_list":                     {"order_by", "sort"},
	"admin.cluster_agent_token_list":               {"order_by", "sort"},
	"admin.error_tracking_list":                    {"order_by", "sort"},
	"admin.secure_file_list":                       {"order_by", "sort"},
	"admin.topic_list":                             {"order_by", "sort"},
	"branch.list":                                  {"order_by"},
	"branch.list_protected":                        {"order_by", "sort"},
	"ci_variable.group_list":                       {"order_by", "sort"},
	"ci_variable.instance_list":                    {"order_by", "sort"},
	"ci_variable.list":                             {"order_by", "sort"},
	"dependency.list":                              {"order_by", "sort"},
	"enterprise_user.list":                         {"order_by", "sort"},
	"environment.freeze_list":                      {"order_by", "sort"},
	"environment.list":                             {"order_by", "sort"},
	"environment.protected_list":                   {"order_by", "sort"},
	"external_status_check.list_project_checks":    {"order_by", "sort"},
	"external_status_check.list_project_mr_checks": {"order_by", "sort"},
	"external_status_check.list_project":           {"order_by", "sort"},
	"feature_flags.feature_flag_list":              {"order_by", "sort"},
	"feature_flags.ff_user_list_list":              {"order_by", "sort"},
	"geo.list":                                     {"order_by", "sort"},
	"geo.list_status":                              {"order_by", "sort"},
	"group.badge_list":                             {"order_by", "sort"},
	"group.credential_list_pats":                   {"order_by"},
	"group.credential_list_ssh_keys":               {"order_by", "sort"},
	"group.epic_board_list":                        {"order_by", "sort"},
	"group.event_epic_label_list":                  {"order_by", "sort"},
	"group.get":                                    {"order_by", "sort"},
	"group.group_billable_member_memberships_list": {"order_by", "sort"},
	"group.group_billable_members_list":            {"order_by"},
	"group.group_board_list_lists":                 {"order_by", "sort"},
	"group.group_board_list":                       {"order_by", "sort"},
	"group.group_label_list":                       {"order_by", "sort"},
	"group.group_milestone_issues":                 {"order_by", "sort"},
	"group.group_milestone_list":                   {"order_by"},
	"group.group_milestone_merge_requests":         {"order_by", "sort"},
	"group.group_relations_list_status":            {"order_by", "sort"},
	"group.group_upload_list":                      {"order_by", "sort"},
	"group.hook_list":                              {"order_by", "sort"},
	"group.invited_groups":                         {"order_by", "sort"},
	"group.list_provisioned_users":                 {"order_by", "sort"},
	"group.members":                                {"order_by", "sort"},
	"group.protected_branch_list":                  {"order_by", "sort"},
	"group.protected_env_list":                     {"order_by", "sort"},
	"group.release_list":                           {"order_by"},
	"group.saml_users_list":                        {"order_by", "sort"},
	"group.transfer_locations":                     {"order_by", "sort"},
	"issue.discussion_list":                        {"order_by", "sort"},
	"issue.emoji_issue_list":                       {"order_by", "sort"},
	"issue.emoji_issue_note_list":                  {"order_by", "sort"},
	"issue.event_issue_iteration_list":             {"order_by", "sort"},
	"issue.event_issue_label_list":                 {"order_by", "sort"},
	"issue.event_issue_milestone_list":             {"order_by", "sort"},
	"issue.event_issue_state_list":                 {"order_by", "sort"},
	"issue.event_issue_weight_list":                {"order_by", "sort"},
	"issue.mrs_closing":                            {"order_by", "sort"},
	"issue.mrs_related":                            {"order_by", "sort"},
	"job.token_scope_list_groups":                  {"order_by", "sort"},
	"job.token_scope_list_inbound":                 {"order_by", "sort"},
	"merge_request.commits":                        {"order_by", "sort"},
	"merge_request.emoji_mr_list":                  {"order_by", "sort"},
	"merge_request.emoji_mr_note_list":             {"order_by", "sort"},
	"merge_request.event_mr_label_list":            {"order_by", "sort"},
	"merge_request.event_mr_milestone_list":        {"order_by", "sort"},
	"merge_request.event_mr_state_list":            {"order_by", "sort"},
	"merge_request.issues_closed":                  {"order_by", "sort"},
	"merge_request.related_issues":                 {"order_by", "sort"},
	"merge_train.list_branch":                      {"order_by"},
	"merge_train.list_project":                     {"order_by"},
	"mr_review.discussion_list":                    {"order_by", "sort"},
	"mr_review.draft_note_list":                    {"order_by", "sort"},
	"package.protection_rule_list":                 {"order_by", "sort"},
	"package.registry_list_group":                  {"order_by", "sort"},
	"package.registry_list_project":                {"order_by", "sort"},
	"pipeline.schedule_list":                       {"order_by", "sort"},
	"pipeline.schedule_list_triggered_pipelines":   {"order_by"},
	"pipeline.trigger_list":                        {"order_by", "sort"},
	"project.approval_rule_list":                   {"order_by", "sort"},
	"project.badge_list":                           {"order_by", "sort"},
	"project.board_list_list":                      {"order_by", "sort"},
	"project.board_list":                           {"order_by", "sort"},
	"project.hook_list":                            {"order_by", "sort"},
	"project.label_list":                           {"order_by", "sort"},
	"project.list_groups":                          {"order_by", "sort"},
	"project.list_invited_groups":                  {"order_by", "sort"},
	"project.list_starrers":                        {"order_by", "sort"},
	"project.list_users":                           {"order_by", "sort"},
	"project.members":                              {"order_by", "sort"},
	"project.milestone_issues":                     {"order_by", "sort"},
	"project.milestone_list":                       {"order_by"},
	"project.milestone_merge_requests":             {"order_by", "sort"},
	"project.mirror_list":                          {"order_by", "sort"},
	"project.pages_domain_list":                    {"order_by", "sort"},
	"project.upload_list":                          {"order_by", "sort"},
	"release.link_list":                            {"order_by", "sort"},
	"repository.commit_comments":                   {"order_by", "sort"},
	"repository.commit_diff":                       {"order_by", "sort"},
	"repository.commit_discussion_list":            {"order_by", "sort"},
	"repository.commit_list":                       {"order_by", "sort"},
	"repository.commit_refs":                       {"order_by", "sort"},
	"repository.file_history":                      {"order_by", "sort"},
	"repository.tree":                              {"order_by", "sort"},
	"runner.controller_list":                       {"order_by", "sort"},
	"runner.controller_token_list":                 {"order_by", "sort"},
	"runner.list_all":                              {"order_by", "sort"},
	"runner.list_group":                            {"order_by", "sort"},
	"runner.list":                                  {"order_by", "sort"},
	"runner.list_project":                          {"order_by", "sort"},
	"snippet.discussion_list":                      {"order_by", "sort"},
	"snippet.emoji_snippet_list":                   {"order_by", "sort"},
	"snippet.emoji_snippet_note_list":              {"order_by", "sort"},
	"snippet.explore":                              {"order_by", "sort"},
	"snippet.list_all":                             {"order_by", "sort"},
	"snippet.list":                                 {"order_by", "sort"},
	"snippet.project_list":                         {"order_by", "sort"},
	"storage_move.retrieve_all_group":              {"order_by", "sort"},
	"storage_move.retrieve_all_project":            {"order_by", "sort"},
	"storage_move.retrieve_all_snippet":            {"order_by", "sort"},
	"storage_move.retrieve_group":                  {"order_by", "sort"},
	"storage_move.retrieve_project":                {"order_by", "sort"},
	"storage_move.retrieve_snippet":                {"order_by", "sort"},
	"tag.list_protected":                           {"order_by", "sort"},
	"template.ci_yml_list":                         {"order_by", "sort"},
	"template.dockerfile_list":                     {"order_by", "sort"},
	"template.gitignore_list":                      {"order_by", "sort"},
	"template.license_list":                        {"order_by", "sort"},
	"template.project_template_list":               {"order_by", "sort"},
	"user.activities":                              {"order_by", "sort"},
	"user.contribution_events":                     {"order_by"},
	"user.emails_for_user":                         {"order_by", "sort"},
	"user.event_list_contributions":                {"order_by"},
	"user.event_list_project":                      {"order_by"},
	"user.list_impersonation_tokens":               {"order_by"},
	"user.memberships":                             {"order_by", "sort"},
	"user.namespace_list":                          {"order_by", "sort"},
	"user.ssh_keys_for_user":                       {"order_by", "sort"},
	"user.ssh_keys":                                {"order_by", "sort"},
	"user.todo_list":                               {"order_by", "sort"},
}

// TestBuildActionCatalog_OrderingNoRouteDeclares_IsRefusedBeforeAnyRequest
// holds every action of orderingNoRouteDeclares to the withdrawal: its served
// input schema lacks the key, and its handler refuses the key as an unknown
// field before it sends anything. The catalog is built over clients that
// cannot reach an instance, so an error naming the unknown field is the
// decoder's and not a refused request's. An action is looked up in the
// self-managed and the GitLab.com Ultimate catalogs, and one neither holds
// fails, so the table cannot keep an action the catalog lost.
func TestBuildActionCatalog_OrderingNoRouteDeclares_IsRefusedBeforeAnyRequest(t *testing.T) {
	catalogs := []*actioncatalog.Catalog{
		mustBuildActionCatalog(t, UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true}),
		mustBuildActionCatalog(t, UnboundClient(true), ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true}),
	}
	for _, id := range slices.Sorted(maps.Keys(orderingNoRouteDeclares)) {
		t.Run(id, func(t *testing.T) {
			var action actioncatalog.Action
			found := false
			for _, catalog := range catalogs {
				if action, found = catalog.Action(actioncatalog.ActionID(id)); found {
					break
				}
			}
			if !found {
				t.Fatalf("no catalog holds %s", id)
			}
			props, _ := action.Route.InputSchema["properties"].(map[string]any)
			for _, key := range orderingNoRouteDeclares[id] {
				if _, offered := props[key]; offered {
					t.Errorf("input schema offers %s, which no route of %s declares", key, id)
				}
				_, err := action.Route.Handler(t.Context(), map[string]any{key: "x"})
				if err == nil || !strings.Contains(err.Error(), `unknown field "`+key+`"`) {
					t.Errorf("Handler(%s) error = %v, want it refused as an unknown field", key, err)
				}
			}
		})
	}
}

// predefinedFilterWords are the text filters GitLab reads None and Any in
// beside a name, by the list action that offers them. The issue lists' title
// of a milestone is left out: GitLab plans to drop the words there and sends
// its callers to milestone_id, which those lists offer with its own values.
var predefinedFilterWords = map[actioncatalog.ActionID][]string{
	"merge_request.list":                    {"labels", "milestone", "my_reaction_emoji"},
	"merge_request.list_global":             {"labels", "milestone", "my_reaction_emoji"},
	"merge_request.list_group":              {"labels", "milestone", "my_reaction_emoji"},
	"environment.deployment_merge_requests": {"labels", "milestone", "my_reaction_emoji"},
	"issue.list":                            {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
	"issue.list_group":                      {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
	"issue.list_all":                        {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
	"issue.statistics_get":                  {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
	"issue.statistics_get_group":            {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
	"issue.statistics_get_project":          {"labels", "my_reaction_emoji", "iteration_id", "milestone_id", "weight", "epic_id"},
}

// TestBuildActionCatalog_FiltersThatTakeAWord_NameItInTheirSchema holds every
// filter of predefinedFilterWords to saying that it takes None and Any, in its
// description or its published values: a caller who reads only that it takes a
// name has no way to ask for what has no label, milestone or iteration.
func TestBuildActionCatalog_FiltersThatTakeAWord_NameItInTheirSchema(t *testing.T) {
	catalog := mustBuildActionCatalog(t, UnboundClient(false), ActionCatalogOptions{Tier: edition.Ultimate})
	for _, id := range slices.Sorted(maps.Keys(predefinedFilterWords)) {
		for _, param := range predefinedFilterWords[id] {
			t.Run(string(id)+"/"+param, func(t *testing.T) {
				action, found := catalog.Action(id)
				if !found {
					t.Fatalf("no catalog action %s", id)
				}
				property, offered := schemaPropertyAt(action.Route.InputSchema, param)
				if !offered {
					t.Fatalf("%s offers no %s", id, param)
				}
				published := strings.ToLower(fmt.Sprint(property["description"], property["enum"]))
				if !strings.Contains(published, "none") || !strings.Contains(published, "any") {
					t.Errorf("%s of %s does not name both None and Any: %s", param, id, published)
				}
			})
		}
	}
}
