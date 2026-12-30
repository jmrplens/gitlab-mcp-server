// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains canonical-route tests for pipeline schedule actions.
package pipelineschedules

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	actionSpecScheduleJSON = `{"id":1,"description":"Nightly","ref":"main","cron":"0 1 * * *","cron_timezone":"UTC","active":true,"owner":{"username":"admin"}}`
	actionSpecVariableJSON = `{"key":"K","value":"V","variable_type":"env_var"}`
)

// TestActionSpecs_CallAllRoutes exercises every pipeline schedule tool through its canonical route.
func TestActionSpecs_CallAllRoutes(t *testing.T) {
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, pipelineScheduleActionHandler())))

	tests := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"list", "gitlab_pipeline_schedule_list", map[string]any{"project_id": "1"}},
		{"get", "gitlab_pipeline_schedule_get", map[string]any{"project_id": "1", "schedule_id": 1}},
		{"create", "gitlab_pipeline_schedule_create", map[string]any{"project_id": "1", "description": "nightly", "ref": "main", "cron": "0 1 * * *"}},
		{"update", "gitlab_pipeline_schedule_update", map[string]any{"project_id": "1", "schedule_id": 1, "description": "updated"}},
		{"delete", "gitlab_pipeline_schedule_delete", map[string]any{"project_id": "1", "schedule_id": 1}},
		{"run", "gitlab_pipeline_schedule_run", map[string]any{"project_id": "1", "schedule_id": 1}},
		{"take_ownership", "gitlab_pipeline_schedule_take_ownership", map[string]any{"project_id": "1", "schedule_id": 1}},
		{"create_variable", "gitlab_pipeline_schedule_create_variable", map[string]any{"project_id": "1", "schedule_id": 1, "key": "K", "value": "V"}},
		{"get_variable", "gitlab_pipeline_schedule_get_variable", map[string]any{"project_id": "1", "schedule_id": 1, "key": "K"}},
		{"edit_variable", "gitlab_pipeline_schedule_edit_variable", map[string]any{"project_id": "1", "schedule_id": 1, "key": "K", "value": "V2"}},
		{"delete_variable", "gitlab_pipeline_schedule_delete_variable", map[string]any{"project_id": "1", "schedule_id": 1, "key": "K"}},
		{"list_triggered_pipelines", "gitlab_pipeline_schedule_list_triggered_pipelines", map[string]any{"project_id": "1", "schedule_id": 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.tool, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.tool)
			}
		})
	}
}

// TestActionSpecs_VariableValueGuidance verifies schedule variable actions keep
// value guidance in their catalog metadata and schemas.
func TestActionSpecs_VariableValueGuidance(t *testing.T) {
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, pipelineScheduleActionHandler())))

	for _, toolName := range []string{"gitlab_pipeline_schedule_create_variable", "gitlab_pipeline_schedule_edit_variable"} {
		t.Run(toolName, func(t *testing.T) {
			guidance := byTool[toolName].ParameterGuidance["value"]
			if guidance.SemanticRole != "pipeline_schedule_variable_value" {
				t.Fatalf("%s value SemanticRole = %q, want pipeline_schedule_variable_value", toolName, guidance.SemanticRole)
			}
			if !strings.Contains(guidance.ValueSource, "Supply an explicit value") {
				t.Fatalf("%s value ValueSource = %q, want explicit value guidance", toolName, guidance.ValueSource)
			}
			description := schemaPropertyDescription(t, byTool[toolName].Route.InputSchema, "value")
			if !strings.Contains(description, "Required") {
				t.Fatalf("%s value schema description = %q, want required guidance", toolName, description)
			}
		})
	}
}

// TestActionSpecs_TriggeredPipelineFilters_SayWhatGitLabDoesWithThem verifies
// that the six filters over a schedule's pipelines name the release that
// reads them, since an older instance answers every run instead, and that the
// scope says branches and tags keep one pipeline of each ref: a schedule runs
// on one ref, so a model told otherwise reads its last run as its history.
func TestActionSpecs_TriggeredPipelineFilters_SayWhatGitLabDoesWithThem(t *testing.T) {
	spec := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, pipelineScheduleActionHandler())))["gitlab_pipeline_schedule_list_triggered_pipelines"]
	const release = "GitLab reads it from 18.6, and an older instance ignores it and lists every run"
	for _, name := range []string{"scope", "status", "created_after", "created_before", "updated_after", "updated_before"} {
		t.Run(name, func(t *testing.T) {
			if got := schemaPropertyDescription(t, spec.Route.InputSchema, name); !strings.Contains(got, release) {
				t.Errorf("%s description = %q, want it to say %q", name, got, release)
			}
		})
	}
	const latest = "branches or tags for the latest one alone of each branch or tag that still exists"
	if got := schemaPropertyDescription(t, spec.Route.InputSchema, "scope"); !strings.Contains(got, latest) {
		t.Errorf("scope description = %q, want it to say %q", got, latest)
	}
	if strings.Contains(spec.Usage, "scope") {
		t.Errorf("Usage = %q, want no advice to narrow the history by scope", spec.Usage)
	}
}

// TestActionSpecs_Cron_IsHeldToACronLine verifies that the two actions that
// send a cron expression publish it with toolutil.CronPattern, so a model
// reading the schema knows the form GitLab parses, and find's example fills it
// with a cron line rather than the "value" GitLab refused (issue 1272). No
// other action carries the pattern.
func TestActionSpecs_Cron_IsHeldToACronLine(t *testing.T) {
	sendsCron := map[string]bool{"gitlab_pipeline_schedule_create": true, "gitlab_pipeline_schedule_update": true}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, pipelineScheduleActionHandler())) {
		t.Run(spec.IndividualTool.Name, func(t *testing.T) {
			properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
			cron, hasCron := properties["cron"].(map[string]any)
			if hasCron != sendsCron[spec.IndividualTool.Name] {
				t.Fatalf("%s has a cron property: %t, want %t", spec.IndividualTool.Name, hasCron, sendsCron[spec.IndividualTool.Name])
			}
			if hasCron && cron["pattern"] != toolutil.CronPattern {
				t.Errorf("%s cron pattern = %v, want toolutil.CronPattern", spec.IndividualTool.Name, cron["pattern"])
			}
		})
	}
}

// TestActionSpecs_DeleteOutputs verifies delete routes preserve their success messages.
func TestActionSpecs_DeleteOutputs(t *testing.T) {
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, pipelineScheduleActionHandler())))

	scheduleResult, err := byTool["gitlab_pipeline_schedule_delete"].Route.Handler(t.Context(), map[string]any{"project_id": "1", "schedule_id": 1})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_pipeline_schedule_delete) error: %v", err)
	}
	scheduleOut, ok := scheduleResult.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_pipeline_schedule_delete) returned %T, want toolutil.DeleteOutput", scheduleResult)
	}
	if scheduleOut.Message != "Successfully deleted pipeline schedule." {
		t.Fatalf("schedule delete message = %q", scheduleOut.Message)
	}

	variableResult, err := byTool["gitlab_pipeline_schedule_delete_variable"].Route.Handler(t.Context(), map[string]any{"project_id": "1", "schedule_id": 1, "key": "K"})
	if err != nil {
		t.Fatalf("Route.Handler(gitlab_pipeline_schedule_delete_variable) error: %v", err)
	}
	variableOut, ok := variableResult.(toolutil.DeleteOutput)
	if !ok {
		t.Fatalf("Route.Handler(gitlab_pipeline_schedule_delete_variable) returned %T, want toolutil.DeleteOutput", variableResult)
	}
	if variableOut.Message != "Successfully deleted pipeline schedule variable \"K\"." {
		t.Fatalf("variable delete message = %q", variableOut.Message)
	}
}

// TestActionSpecs_MutationErrors verifies mutating route failures propagate.
func TestActionSpecs_MutationErrors(t *testing.T) {
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, `[]`)
			return
		}
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
	}))))

	tests := []struct {
		tool string
		args map[string]any
	}{
		{"gitlab_pipeline_schedule_delete", map[string]any{"project_id": "42", "schedule_id": 1}},
		{"gitlab_pipeline_schedule_delete_variable", map[string]any{"project_id": "42", "schedule_id": 1, "key": "VAR"}},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			_, err := byTool[tt.tool].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatal("expected route error")
			}
		})
	}
}

// TestCatalogSurface_DeleteConfirmDeclined covers destructive confirmation when the user declines.
func TestCatalogSurface_DeleteConfirmDeclined(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(client))

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	for _, toolName := range []string{"gitlab_pipeline_schedule_delete", "gitlab_pipeline_schedule_delete_variable"} {
		toolutil.RegisterSurfaceToolFromSpec(server, byTool[toolName], toolutil.SurfaceToolRegisterOptions{
			Description: "Test pipeline schedule destructive confirmation.",
			Icons:       toolutil.IconSchedule,
		})
	}

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		session.Close()
		_ = serverSession.Wait()
	})

	tests := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_pipeline_schedule_delete", map[string]any{"project_id": "42", "schedule_id": 1}},
		{"gitlab_pipeline_schedule_delete_variable", map[string]any{"project_id": "42", "schedule_id": 1, "key": "VAR"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.name, Arguments: tt.args})
			if callErr != nil {
				t.Fatalf("CallTool(%s) error: %v", tt.name, callErr)
			}
			if result == nil {
				t.Fatalf("expected non-nil result for declined confirmation on %s", tt.name)
			}
		})
	}
}

func pipelineScheduleActionHandler() http.Handler {
	handler := http.NewServeMux()
	handler.HandleFunc("GET /api/v4/projects/1/pipeline_schedules", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+actionSpecScheduleJSON+`]`)
	})
	handler.HandleFunc("GET /api/v4/projects/1/pipeline_schedules/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecScheduleJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/1/pipeline_schedules", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecScheduleJSON)
	})
	handler.HandleFunc("PUT /api/v4/projects/1/pipeline_schedules/1", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecScheduleJSON)
	})
	handler.HandleFunc("DELETE /api/v4/projects/1/pipeline_schedules/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /api/v4/projects/1/pipeline_schedules/1/play", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	handler.HandleFunc("POST /api/v4/projects/1/pipeline_schedules/1/take_ownership", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecScheduleJSON)
	})
	handler.HandleFunc("POST /api/v4/projects/1/pipeline_schedules/1/variables", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, actionSpecVariableJSON)
	})
	handler.HandleFunc("GET /api/v4/projects/1/pipeline_schedules/1/variables/K", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecVariableJSON)
	})
	handler.HandleFunc("PUT /api/v4/projects/1/pipeline_schedules/1/variables/K", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"key":"K","value":"V2","variable_type":"env_var"}`)
	})
	handler.HandleFunc("DELETE /api/v4/projects/1/pipeline_schedules/1/variables/K", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, actionSpecVariableJSON)
	})
	handler.HandleFunc("GET /api/v4/projects/1/pipeline_schedules/1/pipelines", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[{"id":100,"iid":10,"ref":"main","sha":"abc","status":"success","source":"schedule","web_url":"https://example.com/p/100"}]`)
	})
	return handler
}

func pipelineScheduleSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		toolName := spec.IndividualTool.Name
		if toolName == "" {
			t.Fatalf("spec %s missing IndividualTool.Name", spec.Name)
		}
		if _, exists := byTool[toolName]; exists {
			t.Fatalf("duplicate individual tool %q", toolName)
		}
		byTool[toolName] = spec
	}
	return byTool
}

func schemaPropertyDescription(t *testing.T, schema map[string]any, propertyName string) string {
	t.Helper()
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties = %T, want map[string]any", schema["properties"])
	}
	property, ok := properties[propertyName].(map[string]any)
	if !ok {
		t.Fatalf("schema property %q = %T, want map[string]any", propertyName, properties[propertyName])
	}
	description, ok := property["description"].(string)
	if !ok {
		t.Fatalf("schema property %q description = %T, want string", propertyName, property["description"])
	}
	return description
}

// TestActionSpecs_ScheduleOwnership_IsAskedForOnlyWhereGitLabAsks holds the
// run and take-ownership usages to GitLab's schedule policy: whoever may
// create pipelines in the project may run a schedule, while editing one, or
// writing its variables, takes its ownership. A run that asks for the ownership
// first sends a model to a destructive call it does not need, one the previous
// owner cannot undo.
func TestActionSpecs_ScheduleOwnership_IsAskedForOnlyWhereGitLabAsks(t *testing.T) {
	byTool := pipelineScheduleSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	tests := []struct{ tool, want, notWant string }{
		{"gitlab_pipeline_schedule_run", "Requires the Developer role or higher, not the schedule's ownership", "Only the schedule owner"},
		{"gitlab_pipeline_schedule_take_ownership", "is a prerequisite for editing schedules owned by others, not for running them", "editing or running"},
		{"gitlab_pipeline_schedule_update", "Only the schedule owner can edit", "Developer"},
		{"gitlab_pipeline_schedule_create_variable", "Only the schedule owner can create or edit variables, and only where the project lets them set pipeline variables.", "manage variables"},
		{"gitlab_pipeline_schedule_edit_variable", "Only the schedule owner can create or edit variables, and only where the project lets them set pipeline variables.", "manage variables"},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			usage := byTool[tt.tool].Usage
			if !strings.Contains(usage, tt.want) {
				t.Errorf("Usage = %q, want it to say %q", usage, tt.want)
			}
			if strings.Contains(usage, tt.notWant) {
				t.Errorf("Usage = %q, want it not to say %q", usage, tt.notWant)
			}
		})
	}
}

// TestPipelineScheduleOptions_UnknownToolKeepsGenericUsage verifies the
// decorateScheduleMeta no-op path: a tool name with no scheduleActionMeta entry
// retains the generic placeholder usage rather than panicking.
func TestPipelineScheduleOptions_UnknownToolKeepsGenericUsage(t *testing.T) {
	options := pipelineScheduleOptions("schedule_unknown", "gitlab_pipeline_schedule_unknown")
	if options.Usage != "Use to execute pipelineschedules domain action." {
		t.Errorf("Usage = %q, want generic placeholder", options.Usage)
	}
	if options.IndividualTool.Description != "" {
		t.Errorf("Description = %q, want empty for unknown tool", options.IndividualTool.Description)
	}
}

// TestScheduleActionMeta_EveryTool_IsDecoratedFromItsEntry holds every served
// schedule spec to the metadata entry written for it: the usage line, the
// aliases with the generic tool-name alias gone, the related actions and the
// individual-tool description. The four guards in decorateScheduleMeta are
// evaluated one way only by this table, so a guard inverted leaves every tool
// on the generic placeholder, which is the text gitlab_find_action searches
// and the list a model is offered next, and nothing asserted it before. An
// entry no served tool reads is reported too, since a table row nobody
// projects is metadata nobody can reach.
func TestScheduleActionMeta_EveryTool_IsDecoratedFromItsEntry(t *testing.T) {
	served := map[string]struct{}{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		name := spec.IndividualTool.Name
		served[name] = struct{}{}
		t.Run(name, func(t *testing.T) {
			meta, ok := scheduleActionMeta[name]
			if !ok {
				t.Fatalf("%s: no discovery metadata entry", name)
			}
			if spec.Usage != meta.usage {
				t.Errorf("Usage = %q, want the entry's %q", spec.Usage, meta.usage)
			}
			if !slices.Equal(spec.Aliases, meta.aliases) {
				t.Errorf("Aliases = %v, want the entry's %v", spec.Aliases, meta.aliases)
			}
			if !slices.Equal(spec.RelatedActions, meta.related) {
				t.Errorf("RelatedActions = %v, want the entry's %v", spec.RelatedActions, meta.related)
			}
			if spec.IndividualTool.Description != meta.description {
				t.Errorf("Description = %q, want the entry's %q", spec.IndividualTool.Description, meta.description)
			}
		})
	}
	for name := range scheduleActionMeta {
		if _, ok := served[name]; !ok {
			t.Errorf("scheduleActionMeta names %q, which no spec projects", name)
		}
	}
}

// TestDecorateScheduleMeta_PartialEntry_KeepsWhatTheEntryDoesNotCarry holds
// each decoration to applying only for a field its entry carries. Every entry
// today fills every field, so this planted empty one is the only thing that
// evaluates the four guards the other way: an entry added without aliases or
// related actions must keep what the options already held rather than replace
// it with nothing, and an emptied alias list is an action gitlab_find_action
// can reach by no name at all.
func TestDecorateScheduleMeta_PartialEntry_KeepsWhatTheEntryDoesNotCarry(t *testing.T) {
	const tool = "gitlab_pipeline_schedule_partial_entry_probe"
	generic := pipelineScheduleOptions("schedule_partial_entry_probe", tool)
	// The generic options relate to nothing, so give the guard something to keep.
	generic.RelatedActions = []string{actionScheduleList}
	options := generic

	scheduleActionMeta[tool] = scheduleActionMetaEntry{}
	t.Cleanup(func() { delete(scheduleActionMeta, tool) })
	decorateScheduleMeta(&options, tool)

	if options.Usage != generic.Usage {
		t.Errorf("Usage = %q, want the generic %q kept", options.Usage, generic.Usage)
	}
	if !slices.Equal(options.Aliases, generic.Aliases) {
		t.Errorf("Aliases = %v, want the generic %v kept", options.Aliases, generic.Aliases)
	}
	if !slices.Equal(options.RelatedActions, generic.RelatedActions) {
		t.Errorf("RelatedActions = %v, want %v kept", options.RelatedActions, generic.RelatedActions)
	}
	if options.IndividualTool.Description != generic.IndividualTool.Description {
		t.Errorf("Description = %q, want the generic %q kept", options.IndividualTool.Description, generic.IndividualTool.Description)
	}
}

// TestToPipelineInputs_EmptyReturnsNil verifies the empty-slice branch of
// toPipelineInputs returns nil so omitempty drops the field on the wire.
func TestToPipelineInputs_EmptyReturnsNil(t *testing.T) {
	if got := toPipelineInputs(nil); got != nil {
		t.Errorf("toPipelineInputs(nil) = %v, want nil", got)
	}
}

// TestPipelineScheduleConverters_NilSubObjects verifies the nil-guard branches
// of the schedule sub-object converters return nil.
func TestPipelineScheduleConverters_NilSubObjects(t *testing.T) {
	if ownerOutput(nil) != nil {
		t.Error("ownerOutput(nil) != nil")
	}
	if lastPipelineOutput(nil) != nil {
		t.Error("lastPipelineOutput(nil) != nil")
	}
	if variableObjects(nil) != nil {
		t.Error("variableObjects(nil) != nil")
	}
	if inputObjects(nil) != nil {
		t.Error("inputObjects(nil) != nil")
	}
}
