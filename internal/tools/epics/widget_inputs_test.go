// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epics

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// docsField is a custom field value as the epic actions take it, and
// docsFieldSent the same value as GitLab does.
var (
	docsField     = []toolutil.WorkItemCustomFieldValue{{CustomFieldID: 1, TextValue: new("Docs")}}
	docsFieldSent = []any{map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/1", "textValue": "Docs"}}
)

// TestCreate_UnmodeledInputs_ReachTheWire proves the creation inputs client-go
// has no field for arrive in the mutation, which the mock validates against
// the pinned schema.
func TestCreate_UnmodeledInputs_ReachTheWire(t *testing.T) {
	var sent map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("ParseGraphQLVariables: %v", err)
			http.Error(w, "ParseGraphQLVariables", http.StatusInternalServerError)
			return
		}
		sent, _ = vars["input"].(map[string]any)
		testutil.RespondJSON(w, http.StatusOK, createResponseJSON)
	}))
	if _, err := Create(t.Context(), client, CreateInput{
		FullPath: testFullPath, Title: "T",
		CustomFields: docsField, DatesFixed: new(false),
	}); err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if got := sent["customFieldsWidget"]; !reflect.DeepEqual(got, docsFieldSent) {
		t.Errorf("customFieldsWidget = %#v, want %#v", got, docsFieldSent)
	}
	if got, want := sent["startAndDueDateWidget"], map[string]any{"isFixed": false}; !reflect.DeepEqual(got, want) {
		t.Errorf("startAndDueDateWidget = %#v, want %#v", got, want)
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
		{"custom_fields", UpdateInput{CustomFields: docsField}, "customFieldsWidget", docsFieldSent},
		{
			"dates_fixed",
			UpdateInput{StartDate: new("2026-01-05"), DatesFixed: new(true)},
			"startAndDueDateWidget",
			map[string]any{"startDate": "2026-01-05", "isFixed": true},
		},
		{"confidential", UpdateInput{Confidential: new(false)}, "confidential", false},
		{
			"subscribed",
			UpdateInput{Subscribed: new(true)},
			"notificationsWidget",
			map[string]any{"subscribed": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, sent := recordEpicUpdate(t)
			tc.input.FullPath, tc.input.IID = testFullPath, 1
			if _, err := Update(t.Context(), testutil.NewTestClient(t, handler), tc.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			input := sent()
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
// GitLab would refuse or ignore is refused by naming what to send, with
// nothing sent.
func TestWrites_IncompleteInputs_AreRefusedBeforeAnyRequest(t *testing.T) {
	derived := toolutil.WorkItemContentInputs{DatesFixed: new(false)}
	const wantDates = "dates_fixed false has GitLab derive both dates"
	create := func(input CreateInput) func(*testing.T) error {
		return func(t *testing.T) error {
			t.Helper()
			input.FullPath, input.Title = testFullPath, "T"
			_, err := Create(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
			return err
		}
	}
	update := func(input UpdateInput) func(*testing.T) error {
		return func(t *testing.T) error {
			t.Helper()
			input.FullPath, input.IID = testFullPath, 1
			_, err := Update(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
			return err
		}
	}
	cases := []struct {
		name string
		run  func(*testing.T) error
		want string
	}{
		{"create with a start date", create(CreateInput{StartDate: "2026-01-01", WorkItemContentInputs: derived}), wantDates},
		{"create with a due date", create(CreateInput{DueDate: "2026-01-01", WorkItemContentInputs: derived}), wantDates},
		{"update removing the start date", update(UpdateInput{StartDate: new(""), WorkItemContentInputs: derived}), wantDates},
		{"update with a due date", update(UpdateInput{DueDate: new("2026-01-01"), WorkItemContentInputs: derived}), wantDates},
		{
			"update with no time spent", update(UpdateInput{Timelog: &toolutil.WorkItemTimelog{}}),
			"timelog.time_spent must start with a number",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(t); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want a refusal that says %q", err, tc.want)
			}
		})
	}
}

// TestUpdateInput_Confidential_SaysWhenGitLabIgnoresIt holds the description to
// what GitLab does for the author of an epic with no role in its group: it
// saves the title and drops the confidentiality, answering a success.
func TestUpdateInput_Confidential_SaysWhenGitLabIgnoresIt(t *testing.T) {
	field, ok := reflect.TypeFor[UpdateInput]().FieldByName("Confidential")
	if !ok {
		t.Fatal("UpdateInput has no Confidential")
	}
	if description := field.Tag.Get("jsonschema"); !strings.Contains(description, "Ignored without an error when") {
		t.Errorf("confidential is described as %q, want it to say when GitLab ignores it", description)
	}
}

// TestEpicUpdateEnumOverrides_ConstrainTheActivityInputs verifies the closed
// lists of the shared inputs are published on the epic update.
func TestEpicUpdateEnumOverrides_ConstrainTheActivityInputs(t *testing.T) {
	found := map[string]bool{}
	for _, override := range epicUpdateEnumOverrides() {
		found[override.PropertyPath] = true
	}
	for _, property := range []string{"award_emoji.action", "current_user_todos.action", "timelog.spent_at"} {
		t.Run(property, func(t *testing.T) {
			if !found[property] {
				t.Errorf("no override of %s", property)
			}
		})
	}
}
