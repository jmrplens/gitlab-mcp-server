// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestLegacyOutputWrappers_ReturnUnderlyingErrors verifies the action-spec
// compatibility wrappers propagate errors from their underlying project calls.
func TestLegacyOutputWrappers_ReturnUnderlyingErrors(t *testing.T) {
	client := testutil.NewTestClient(t, http.NotFoundHandler())
	ctx := testutil.CancelledCtx(t)

	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "delete hook",
			call: func() error {
				_, err := DeleteHookOutput(ctx, client, DeleteHookInput{ProjectID: "42", HookID: 1})
				return err
			},
		},
		{
			name: "delete shared group",
			call: func() error {
				_, err := DeleteSharedGroupOutput(ctx, client, DeleteSharedGroupInput{ProjectID: "42", GroupID: 1})
				return err
			},
		},
		{
			name: "set custom header",
			call: func() error {
				_, err := SetCustomHeaderOutput(ctx, client, SetCustomHeaderInput{ProjectID: "42", HookID: 1, Key: "X-Test", Value: "value"})
				return err
			},
		},
		{
			name: "delete custom header",
			call: func() error {
				_, err := DeleteCustomHeaderOutput(ctx, client, DeleteCustomHeaderInput{ProjectID: "42", HookID: 1, Key: "X-Test"})
				return err
			},
		},
		{
			name: "set webhook URL variable",
			call: func() error {
				_, err := SetWebhookURLVariableOutput(ctx, client, SetWebhookURLVariableInput{ProjectID: "42", HookID: 1, Key: "token", Value: "secret"})
				return err
			},
		},
		{
			name: "delete webhook URL variable",
			call: func() error {
				_, err := DeleteWebhookURLVariableOutput(ctx, client, DeleteWebhookURLVariableInput{ProjectID: "42", HookID: 1, Key: "token"})
				return err
			},
		},
		{
			name: "delete fork relation",
			call: func() error {
				_, err := DeleteForkRelationOutput(ctx, client, DeleteForkRelationInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "delete approval rule",
			call: func() error {
				_, err := DeleteApprovalRuleOutput(ctx, client, DeleteApprovalRuleInput{ProjectID: "42", RuleID: 1})
				return err
			},
		},
		{
			name: "start mirroring",
			call: func() error {
				_, err := StartMirroringOutput(ctx, client, StartMirroringInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "start housekeeping",
			call: func() error {
				_, err := StartHousekeepingOutput(ctx, client, StartHousekeepingInput{ProjectID: "42"})
				return err
			},
		},
		{
			name: "delete push rule",
			call: func() error {
				_, err := DeletePushRuleOutput(ctx, client, DeletePushRuleInput{ProjectID: "42"})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil {
				t.Fatal("expected underlying error")
			}
		})
	}
}

// TestLegacyOutputWrappers_ReturnMessages verifies wrapper success messages.
func TestLegacyOutputWrappers_ReturnMessages(t *testing.T) {
	// The request under test is the write, so the server runs with
	// confirmation switched off: what the guard asks, and when, is held by
	// its own tests.
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v4/projects/42/hooks/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/share/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /api/v4/projects/42/hooks/1/custom_headers/X-Test", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/hooks/1/custom_headers/X-Test", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /api/v4/projects/42/hooks/1/url_variables/token", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{}`)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/hooks/1/url_variables/token", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/fork", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/approval_rules/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v4/projects/42/mirror/pull", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("POST /api/v4/projects/42/housekeeping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/push_rule", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	tests := []struct {
		name string
		call func() (string, error)
		want string
	}{
		{
			name: "delete hook",
			call: func() (string, error) {
				out, err := DeleteHookOutput(context.Background(), client, DeleteHookInput{ProjectID: "42", HookID: 1})
				return out.Message, err
			},
			want: "Successfully deleted webhook 1",
		},
		{
			name: "delete shared group",
			call: func() (string, error) {
				out, err := DeleteSharedGroupOutput(context.Background(), client, DeleteSharedGroupInput{ProjectID: "42", GroupID: 1})
				return out.Message, err
			},
			want: "Successfully deleted shared group 1",
		},
		{
			name: "set custom header",
			call: func() (string, error) {
				out, err := SetCustomHeaderOutput(context.Background(), client, SetCustomHeaderInput{ProjectID: "42", HookID: 1, Key: "X-Test", Value: "value"})
				return out.Message, err
			},
			want: "Custom header \"X-Test\" set",
		},
		{
			name: "delete custom header",
			call: func() (string, error) {
				out, err := DeleteCustomHeaderOutput(context.Background(), client, DeleteCustomHeaderInput{ProjectID: "42", HookID: 1, Key: "X-Test"})
				return out.Message, err
			},
			want: "Custom header \"X-Test\" deleted",
		},
		{
			name: "set webhook URL variable",
			call: func() (string, error) {
				out, err := SetWebhookURLVariableOutput(context.Background(), client, SetWebhookURLVariableInput{ProjectID: "42", HookID: 1, Key: "token", Value: "secret"})
				return out.Message, err
			},
			want: "URL variable \"token\" set",
		},
		{
			name: "delete webhook URL variable",
			call: func() (string, error) {
				out, err := DeleteWebhookURLVariableOutput(context.Background(), client, DeleteWebhookURLVariableInput{ProjectID: "42", HookID: 1, Key: "token"})
				return out.Message, err
			},
			want: "URL variable \"token\" deleted",
		},
		{
			name: "delete fork relation",
			call: func() (string, error) {
				out, err := DeleteForkRelationOutput(context.Background(), client, DeleteForkRelationInput{ProjectID: "42"})
				return out.Message, err
			},
			want: "Fork relation removed",
		},
		{
			name: "delete approval rule",
			call: func() (string, error) {
				out, err := DeleteApprovalRuleOutput(context.Background(), client, DeleteApprovalRuleInput{ProjectID: "42", RuleID: 1})
				return out.Message, err
			},
			want: "Approval rule 1 deleted",
		},
		{
			name: "start mirroring",
			call: func() (string, error) {
				out, err := StartMirroringOutput(context.Background(), client, StartMirroringInput{ProjectID: "42"})
				return out.Message, err
			},
			want: "Mirror update triggered",
		},
		{
			name: "start housekeeping",
			call: func() (string, error) {
				out, err := StartHousekeepingOutput(context.Background(), client, StartHousekeepingInput{ProjectID: "42"})
				return out.Message, err
			},
			want: "Housekeeping started",
		},
		{
			name: "delete push rule",
			call: func() (string, error) {
				out, err := DeletePushRuleOutput(context.Background(), client, DeletePushRuleInput{ProjectID: "42"})
				return out.Message, err
			},
			want: "Successfully deleted push rules",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message, err := tt.call()
			if err != nil {
				t.Fatalf("wrapper call error: %v", err)
			}
			if !strings.Contains(message, tt.want) {
				t.Fatalf("message = %q, want it to contain %q", message, tt.want)
			}
		})
	}
}

// TestProjectOptions_PushRuleAddGuidance verifies catalog guidance tells dynamic
// callers that creating a push rule needs a rule setting, not only project_id.
func TestProjectOptions_PushRuleAddGuidance(t *testing.T) {
	options := projectOptions("gitlab_project_add_push_rule", "push_rule")
	for _, want := range []string{"at least one rule-setting parameter", "commit_message_regex", "project_id alone"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(options.Usage, want) {
				t.Fatalf("Usage = %q, want %q", options.Usage, want)
			}
		})
	}
	if _, ok := options.ParameterGuidance["commit_message_regex"]; !ok {
		t.Fatalf("ParameterGuidance = %#v, want commit_message_regex guidance", options.ParameterGuidance)
	}
}

// TestProjectOptions_PushRuleRelaxUsage_IsTheEditsAlone verifies that the
// confirmation a relaxing edit needs is explained by the edit and by no other
// push rule action: the others never ask for it.
func TestProjectOptions_PushRuleRelaxUsage_IsTheEditsAlone(t *testing.T) {
	for tool, want := range map[string]bool{
		toolProjectEditPushRule:           true,
		toolProjectAddPushRule:            false,
		"gitlab_project_get_push_rules":   false,
		"gitlab_project_delete_push_rule": false,
	} {
		t.Run(tool, func(t *testing.T) {
			usage := projectOptions(tool, tagPushRule).Usage
			if got := strings.Contains(usage, toolutil.PushRuleRelaxUsage); got != want {
				t.Errorf("Usage = %q; naming the relaxing edit = %t, want %t", usage, got, want)
			}
		})
	}
}

// TestActionSpecs_ProjectGetAndListGuidance verifies project metadata actions
// expose disambiguation and constrained sort schemas for meta/dynamic callers.
func TestActionSpecs_ProjectGetAndListGuidance(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client, false)

	getSpec := projectActionSpecByTool(t, specs, "gitlab_project_get")
	for _, want := range []string{"exact project", "group/project", "Do not use search.projects"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(getSpec.Usage, want) {
				t.Fatalf("get Usage = %q, want %q", getSpec.Usage, want)
			}
		})
	}
	if guidance := getSpec.ParameterGuidance["project_id"]; guidance.SemanticRole != "scope_project" || !strings.Contains(guidance.ValueSource, "full namespace path") {
		t.Fatalf("project_id guidance = %+v, want namespace path guidance", guidance)
	}

	listSpec := projectActionSpecByTool(t, specs, "gitlab_project_list")
	if !strings.Contains(listSpec.Usage, "last_activity_at") || strings.Contains(listSpec.Usage, "last_activity_after as an order_by") && !strings.Contains(listSpec.Usage, "Do not use") {
		t.Fatalf("list Usage = %q, want last_activity_at ordering guidance", listSpec.Usage)
	}
	// The route's values (lib/api/projects.rb:179 at v19.6.1-ee), the four
	// statistics sizes included, which GitLab applies to an administrator
	// alone (issue 1670).
	if got := projectSchemaPropertyEnum(t, listSpec.Route.InputSchema, "order_by"); !sameProjectStringSet(got, []string{
		"id", "name", "path", "created_at", "updated_at", "last_activity_at", "similarity", "star_count",
		"repository_size", "storage_size", "packages_size", "wiki_size",
	}) {
		t.Fatalf("order_by enum = %v, want accepted project ordering fields", got)
	}
	if got := projectSchemaPropertyEnum(t, listSpec.Route.InputSchema, "sort"); !sameProjectStringSet(got, []string{"asc", "desc"}) {
		t.Fatalf("sort enum = %v, want asc/desc", got)
	}
}

// TestActionSpecs_ListUserContributed_OffersNoSimilarityOrdering verifies the
// contributed list does not offer order_by=similarity. GitLab's route declares
// it, but orders by similarity only with a search, which this route never
// filters by and the action no longer takes (issue 1838): GitLab.com answered
// order_by=similarity alone with a 500 and, beside a search, left the list
// unordered, on 18 November 2026. The other project lists keep it, since their
// routes read search.
func TestActionSpecs_ListUserContributed_OffersNoSimilarityOrdering(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	specs := ActionSpecs(client, false)

	contributed := projectActionSpecByTool(t, specs, "gitlab_project_list_user_contributed").Route.InputSchema
	if got := projectSchemaPropertyEnum(t, contributed, "order_by"); !sameProjectStringSet(got, []string{
		"id", "name", "path", "created_at", "updated_at", "last_activity_at", "star_count",
		"repository_size", "storage_size", "packages_size", "wiki_size",
	}) {
		t.Errorf("contributed order_by enum = %v, want every project ordering field but similarity", got)
	}
	props, _ := contributed["properties"].(map[string]any)
	orderBy, _ := props["order_by"].(map[string]any)
	if description, _ := orderBy["description"].(string); strings.Contains(description, "similarity") {
		t.Errorf("contributed order_by description = %q, want no mention of similarity", description)
	}
	for _, tool := range []string{"gitlab_project_list_forks", "gitlab_project_list_user_projects", "gitlab_project_list_user_starred"} {
		t.Run(tool, func(t *testing.T) {
			schema := projectActionSpecByTool(t, specs, tool).Route.InputSchema
			if got := projectSchemaPropertyEnum(t, schema, "order_by"); !slices.Contains(got, "similarity") {
				t.Errorf("%s order_by enum = %v, want similarity kept", tool, got)
			}
		})
	}
}

// TestActionSpecs_ProjectCreate_KeepsItsValueSetsBesideTheNameOrPathRule
// verifies the create's schema carries both the anyOf GitLab's
// at_least_one_of of name and path needs and the value sets of its enum
// fields. The anyOf was first added by assigning the override list, which
// threw away the value sets projectOptions had put there and left
// resource_group_default_process_mode described in prose missing a value.
func TestActionSpecs_ProjectCreate_KeepsItsValueSetsBesideTheNameOrPathRule(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	schema := projectActionSpecByTool(t, ActionSpecs(client, false), "gitlab_project_create").Route.InputSchema

	branches, ok := schema["anyOf"].([]any)
	if !ok || len(branches) != 2 {
		t.Fatalf("anyOf = %v, want the name-or-path pair", schema["anyOf"])
	}
	if got := projectSchemaPropertyEnum(t, schema, "resource_group_default_process_mode"); !sameProjectStringSet(got, []string{"unordered", "oldest_first", "newest_first", "newest_ready_first"}) {
		t.Fatalf("resource_group_default_process_mode enum = %v, want the four process modes", got)
	}
}

// TestActionSpecs_ClosedInputs_PublishTheirValues holds the inputs GitLab
// closes to the values it takes: each feature's access level on the two
// creates and the update, with public on the package registry and on Pages
// alone, a hook's branch filter strategy, a rule's one report type and the
// relation of an invited group. A hook event's status stays open, since GitLab
// reads its codes from the Rack release it runs.
func TestActionSpecs_ClosedInputs_PublishTheirValues(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), true) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	want := map[string][]string{
		"hook_add.branch_filter_strategy":          {"wildcard", "regex", "all_branches"},
		"hook_edit.branch_filter_strategy":         {"wildcard", "regex", "all_branches"},
		"approval_rule_create.report_type":         {"code_coverage"},
		"approval_setting_rule_create.report_type": {"code_coverage"},
		"list_invited_groups.relation":             {"direct", "inherited"},
		"hook_event_list.status":                   nil,
	}
	for _, action := range []string{"create", "create_for_user", "update"} {
		for _, feature := range []string{
			"analytics", "builds", "container_registry", "environments", "feature_flags", "forking",
			"infrastructure", "issues", "merge_requests", "model_experiments", "model_registry", "monitor",
			"releases", "repository", "requirements", "security_and_compliance", "snippets", "wiki",
		} {
			want[action+"."+feature+"_access_level"] = []string{"disabled", "private", "enabled"}
		}
		want[action+".package_registry_access_level"] = []string{"disabled", "private", "enabled", "public"}
		want[action+".pages_access_level"] = []string{"disabled", "private", "enabled", "public"}
	}
	testutil.AssertInputEnums(t, schemas, want)
}

// TestActionSpecs_NoGenericMetadata enforces the 1:1 R-META requirement that
// every projects action exposes purpose-specific Usage, natural-language
// aliases beyond the canonical/tool name, RelatedActions cross-links, and a
// "Returns: … See also: …" individual-tool description.
func TestActionSpecs_NoGenericMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client, true)

	for _, spec := range specs {
		tool := spec.IndividualTool.Name
		t.Run(tool, func(t *testing.T) {
			if spec.Usage == "" || strings.HasPrefix(strings.ToLower(spec.Usage), "use to execute") {
				t.Errorf("generic/empty Usage for %s: %q", tool, spec.Usage)
			}
			if !hasNaturalLanguageAlias(spec, tool) {
				t.Errorf("aliases_only for %s: %v", tool, spec.Aliases)
			}
			if len(spec.RelatedActions) == 0 {
				t.Errorf("empty RelatedActions for %s", tool)
			}
			desc := spec.IndividualTool.Description
			if !strings.Contains(desc, "Returns:") || !strings.Contains(desc, "See also:") {
				t.Errorf("missing individual-tool description for %s: %q", tool, desc)
			}
		})
	}
}

// hasNaturalLanguageAlias reports whether spec carries at least one alias that
// is not merely the canonical action ID or the projected individual-tool name.
func hasNaturalLanguageAlias(spec toolutil.ActionSpec, tool string) bool {
	for _, alias := range spec.Aliases {
		if alias != tool && alias != spec.Name && !strings.Contains(alias, ".") {
			return true
		}
	}
	return false
}

func projectActionSpecByTool(t *testing.T, specs []toolutil.ActionSpec, toolName string) toolutil.ActionSpec {
	t.Helper()
	for _, spec := range specs {
		if spec.IndividualTool.Name == toolName {
			return spec
		}
	}
	t.Fatalf("missing action spec for %s", toolName)
	return toolutil.ActionSpec{}
}

func projectSchemaPropertyEnum(t *testing.T, schema map[string]any, propertyName string) []string {
	t.Helper()
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing: %#v", schema)
	}
	property, ok := properties[propertyName].(map[string]any)
	if !ok {
		t.Fatalf("property %q missing: %#v", propertyName, properties)
	}
	values, ok := property["enum"].([]any)
	if !ok {
		t.Fatalf("property %q enum missing or invalid: %#v", propertyName, property["enum"])
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		text, isString := value.(string)
		if !isString {
			t.Fatalf("property %q enum contains non-string %T", propertyName, value)
		}
		out = append(out, text)
	}
	return out
}

func sameProjectStringSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[string]int, len(got))
	for _, value := range got {
		seen[value]++
	}
	for _, value := range want {
		if seen[value] == 0 {
			return false
		}
		seen[value]--
	}
	return true
}
