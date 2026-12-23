// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitems

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestCreate_UnmodeledInputs_ReachTheWire proves each creation input client-go
// has no field for arrives in the mutation beside what client-go sends. The
// mock validates the variables against the pinned schema, so a case here also
// proves GitLab takes the value.
func TestCreate_UnmodeledInputs_ReachTheWire(t *testing.T) {
	cases := []struct {
		name   string
		inputs CreateWidgetInputs
		field  string
		want   any
	}{
		{
			"agent_plan",
			CreateWidgetInputs{AgentPlan: &AgentPlan{Content: new("1. Read"), ReadinessScore: new(int64(0)), ReadinessScoreFeedback: new("No tests")}},
			"agentPlanWidget",
			map[string]any{"content": "1. Read", "readinessScore": float64(0), "readinessScoreFeedback": "No tests"},
		},
		{"severity", CreateWidgetInputs{Severity: "HIGH"}, "severityWidget", map[string]any{"severity": "HIGH"}},
		{"escalation_status", CreateWidgetInputs{EscalationStatus: "TRIGGERED"}, "escalationStatusWidget", map[string]any{"escalationStatus": "TRIGGERED"}},
		{
			"development",
			CreateWidgetInputs{Development: &DevelopmentInput{MergeRequestIDs: []int64{3, 4}, LinkType: "CLOSES"}},
			"developmentWidget",
			map[string]any{"mergeRequestIds": []any{"gid://gitlab/MergeRequest/3", "gid://gitlab/MergeRequest/4"}, "linkType": "CLOSES"},
		},
		{
			"every thread",
			CreateWidgetInputs{DiscussionsToResolve: &DiscussionsToResolveInput{MergeRequestID: 3}},
			"discussionsToResolve",
			map[string]any{"noteableId": "gid://gitlab/MergeRequest/3"},
		},
		{
			"one thread",
			CreateWidgetInputs{DiscussionsToResolve: &DiscussionsToResolveInput{MergeRequestID: 3, DiscussionID: "6a9c"}},
			"discussionsToResolve",
			map[string]any{"noteableId": "gid://gitlab/MergeRequest/3", "discussionId": "6a9c"},
		},
		{"vulnerability_id", CreateWidgetInputs{VulnerabilityID: 5}, "vulnerabilityId", "gid://gitlab/Vulnerability/5"},
		{
			"custom_fields",
			CreateWidgetInputs{CustomFields: []toolutil.WorkItemCustomFieldValue{{CustomFieldID: 1, TextValue: new("Docs")}}},
			"customFieldsWidget",
			[]any{map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/1", "textValue": "Docs"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got graphQLRequest
			client := testutil.NewTestClient(t, recordGraphQL(t, &got, actionSpecWorkItemCreateGraphQLResponse))
			if _, err := Create(t.Context(), client, CreateInput{
				FullPath: testFullPath, WorkItemTypeID: testTypeGID, Title: "T", CreateWidgetInputs: tc.inputs,
			}); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			input := mutationInput(t, got)
			if !reflect.DeepEqual(input[tc.field], tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.field, input[tc.field], tc.want)
			}
			if input["title"] != "T" || len(input) != 4 {
				t.Errorf("mutation input = %v, want the namespace, the type, the title and %s", input, tc.field)
			}
		})
	}
}

// TestUpdate_UnmodeledInputs_ReachTheWire is the same proof for the update.
func TestUpdate_UnmodeledInputs_ReachTheWire(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateInput
		field string
		want  any
	}{
		{
			"agent_plan cleared",
			UpdateInput{AgentPlan: &AgentPlan{Content: new("")}},
			"agentPlanWidget",
			map[string]any{"content": ""},
		},
		{"severity", UpdateInput{Severity: "LOW"}, "severityWidget", map[string]any{"severity": "LOW"}},
		{"confidential", UpdateInput{Confidential: new(false)}, "confidential", false},
		{
			"crm_contacts_operation_mode",
			UpdateInput{CRMContactIDs: []int64{4}, CRMContactsOperationMode: "APPEND"},
			"crmContactsWidget",
			map[string]any{"contactIds": []any{"gid://gitlab/CustomerRelations::Contact/4"}, "operationMode": "APPEND"},
		},
		{
			"progress",
			UpdateInput{Progress: &ProgressInput{CurrentValue: new(int64(0)), StartValue: new(int64(-5)), EndValue: new(int64(5))}},
			"progressWidget",
			map[string]any{"currentValue": float64(0), "startValue": float64(-5), "endValue": float64(5)},
		},
		{"verification_status", UpdateInput{VerificationStatus: "PASSED"}, "verificationStatusWidget", map[string]any{"verificationStatus": "PASSED"}},
		{
			"dates_fixed",
			UpdateInput{DueDate: new("2026-06-30"), DatesFixed: new(true)},
			"startAndDueDateWidget",
			map[string]any{"dueDate": "2026-06-30", "isFixed": true},
		},
		{
			"discussion_locked",
			UpdateInput{DiscussionLocked: new(true)},
			"notesWidget",
			map[string]any{"discussionLocked": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got graphQLRequest
			client := testutil.NewTestClient(t, recordWorkItemUpdate(t, &got))
			tc.input.FullPath, tc.input.IID = testFullPath, 42
			if _, err := Update(t.Context(), client, tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			input := mutationInput(t, got)
			if !reflect.DeepEqual(input[tc.field], tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.field, input[tc.field], tc.want)
			}
			if len(input) != 2 {
				t.Errorf("mutation input = %v, want the id and %s alone", input, tc.field)
			}
		})
	}
}

// TestWrites_IncompleteInputs_AreRefusedBeforeAnyRequest verifies an input
// GitLab would refuse, ignore or read as something else is refused by naming
// what to send, with nothing sent.
func TestWrites_IncompleteInputs_AreRefusedBeforeAnyRequest(t *testing.T) {
	fields := toolutil.WorkItemContentInputs{CustomFields: []toolutil.WorkItemCustomFieldValue{{CustomFieldID: 1}}}
	derived := toolutil.WorkItemContentInputs{DatesFixed: new(false)}
	create := func(input CreateInput) func(*testing.T) error {
		return func(t *testing.T) error {
			t.Helper()
			input.FullPath, input.WorkItemTypeID, input.Title = testFullPath, testTypeGID, "T"
			_, err := Create(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
			return err
		}
	}
	update := func(input UpdateInput) func(*testing.T) error {
		return func(t *testing.T) error {
			t.Helper()
			input.FullPath, input.IID = testFullPath, 42
			_, err := Update(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
			return err
		}
	}
	cases := []struct {
		name string
		run  func(*testing.T) error
		want string
	}{
		{"create custom field with no value", create(CreateInput{WorkItemContentInputs: fields}), "custom_fields[0] names no value"},
		{"create derived dates with a start date", create(CreateInput{StartDate: "2026-01-01", WorkItemContentInputs: derived}), "dates_fixed false"},
		{"create derived dates with a due date", create(CreateInput{DueDate: "2026-01-01", WorkItemContentInputs: derived}), "dates_fixed false"},
		{"create empty agent plan", create(CreateInput{AgentPlan: &AgentPlan{}}), "agent_plan needs content"},
		{"create development with no merge request", create(CreateInput{Development: &DevelopmentInput{LinkType: "CLOSES"}}), "development.merge_request_ids needs"},
		{"create development with a bad merge request", create(CreateInput{Development: &DevelopmentInput{MergeRequestIDs: []int64{0}}}), "development.merge_request_ids"},
		{"create threads of no merge request", create(CreateInput{DiscussionsToResolve: &DiscussionsToResolveInput{DiscussionID: "6a9c"}}), "discussions_to_resolve.merge_request_id"},
		{"create from a negative vulnerability", create(CreateInput{VulnerabilityID: -1}), "vulnerability_id"},
		{"update custom field with no value", update(UpdateInput{WorkItemContentInputs: fields}), "custom_fields[0] names no value"},
		{"update derived dates with a start date", update(UpdateInput{StartDate: new(""), WorkItemContentInputs: derived}), "dates_fixed false"},
		{"update derived dates with a due date", update(UpdateInput{DueDate: new("2026-01-01"), WorkItemContentInputs: derived}), "dates_fixed false"},
		{"update empty agent plan", update(UpdateInput{AgentPlan: &AgentPlan{}}), "agent_plan needs content"},
		{"update to-do with no action", update(UpdateInput{CurrentUserTodos: &toolutil.WorkItemTodoChange{}}), "current_user_todos needs an action"},
		{"update contact mode with no contacts", update(UpdateInput{CRMContactsOperationMode: "REMOVE"}), "needs the contacts in crm_contact_ids"},
		{"update no contacts to append", update(UpdateInput{CRMContactIDs: []int64{}, CRMContactsOperationMode: "APPEND"}), "an empty crm_contact_ids removes every contact only with REPLACE"},
		{"update progress with no value", update(UpdateInput{Progress: &ProgressInput{EndValue: new(int64(5))}}), "progress.current_value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(t); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want a refusal that says %q", err, tc.want)
			}
		})
	}
}

// TestUpdate_ContactsReplacedWithNone_StillAsks verifies an empty contact list
// under the mode that replaces the list still asks before it removes them.
func TestUpdate_ContactsReplacedWithNone_StillAsks(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, err := Update(t.Context(), client, UpdateInput{
		FullPath: testFullPath, IID: 42, CRMContactIDs: []int64{},
		CRMContactsOperationMode: "REPLACE",
	})
	if err == nil || !strings.Contains(err.Error(), "confirm=true") {
		t.Errorf("error = %v, want the request for confirmation", err)
	}
}

// TestUpdateInputs_GuardedByThePermissionOnMetadata_SaySo holds the inputs
// GitLab saves only for a user who may set the metadata of the item to that
// permission. The author of an item with no role in the project may edit its
// title and not these, and the update is answered as a success either way.
func TestUpdateInputs_GuardedByThePermissionOnMetadata_SaySo(t *testing.T) {
	props := workItemToolProperties(t, "gitlab_update_work_item")
	const want = "Ignored without an error when the token's user may not edit the item's metadata"
	for _, name := range []string{"confidential", "custom_fields", "dates_fixed", "discussion_locked", "progress", "severity", "time_estimate", "timelog"} {
		t.Run(name, func(t *testing.T) {
			if description, _ := schemaProperty(t, props, name)["description"].(string); !strings.Contains(description, want) {
				t.Errorf("%s is described as %q, want it to say %q", name, description, want)
			}
		})
	}
}

// TestWriteOverrides_ConstrainEachClosedList verifies every input GitLab reads
// from a closed list or within bounds is published with them.
func TestWriteOverrides_ConstrainEachClosedList(t *testing.T) {
	properties := func(overrides []toolutil.InputSchemaOverride) map[string]map[string]any {
		found := map[string]map[string]any{}
		for _, override := range overrides {
			found[override.PropertyPath] = override.Values
		}
		return found
	}
	create, update := properties(workItemCreateEnumOverrides()), properties(workItemUpdateEnumOverrides())
	cases := []struct {
		name      string
		overrides map[string]map[string]any
		property  string
		key       string
		want      any
	}{
		{"create severity", create, "severity", "enum", []any{"CRITICAL", "HIGH", "LOW", "MEDIUM", "UNKNOWN"}},
		{"update severity", update, "severity", "enum", []any{"CRITICAL", "HIGH", "LOW", "MEDIUM", "UNKNOWN"}},
		{"create escalation status", create, "escalation_status", "enum", []any{"ACKNOWLEDGED", "IGNORED", "RESOLVED", "TRIGGERED"}},
		{"create readiness", create, "agent_plan.readiness_score", "maximum", 100},
		{"create link type", create, "development.link_type", "enum", []any{"CLOSES", "RELATED"}},
		{"update contact mode", update, "crm_contacts_operation_mode", "enum", []any{"APPEND", "REMOVE", "REPLACE"}},
		{"update verification", update, "verification_status", "enum", []any{"FAILED", "PASSED"}},
		{"update emoji action", update, "award_emoji.action", "enum", []any{"ADD", "REMOVE", "TOGGLE"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.overrides[tc.property][tc.key]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s of %s = %v, want %v", tc.key, tc.property, got, tc.want)
			}
		})
	}
}
