// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_inputs_test.go holds the work item inputs client-go has no field
// for to the mutation GitLab receives: each one reaches its widget beside
// what client-go sends, and one that is incomplete is refused in words that
// name what to send.
package toolutil

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// workItemParams collects the params of inputs, failing on a refusal.
func workItemParams(t *testing.T, content WorkItemContentInputs, activity WorkItemActivityInputs) UnmodeledParams {
	t.Helper()
	params := UnmodeledParams{}
	if err := content.AddContentTo(params, false); err != nil {
		t.Fatalf("AddContentTo: %v", err)
	}
	if err := activity.AddActivityTo(params); err != nil {
		t.Fatalf("AddActivityTo: %v", err)
	}
	return params
}

// TestWorkItemInputs_EachInputGitLabDrops_SaysSo holds every input a creation
// or an update adds to the sentence a caller needs: GitLab leaves out the ones
// the token's user may not set and answers the write as a success. The to-dos
// are the exception, since whoever reads an item may have one on it, so a new
// input is either described that way or added here.
func TestWorkItemInputs_EachInputGitLabDrops_SaysSo(t *testing.T) {
	for _, inputs := range []reflect.Type{reflect.TypeFor[WorkItemContentInputs](), reflect.TypeFor[WorkItemActivityInputs]()} {
		for field := range inputs.Fields() {
			name := jsonFieldName(field)
			t.Run(name, func(t *testing.T) {
				description := field.Tag.Get("jsonschema")
				says, dropped := strings.Contains(description, "Ignored without an error when"), name != "current_user_todos"
				if says != dropped {
					t.Errorf("%s is described as %q, want it to say when GitLab ignores it: %t", name, description, dropped)
				}
			})
		}
	}
}

// TestSendWorkItemInput_EachInput_ReachesItsWidget sends each shared input in
// an update of its own and reads the widget out of the mutation, which the
// mock validates against GitLab's schema.
func TestSendWorkItemInput_EachInput_ReachesItsWidget(t *testing.T) {
	cases := []struct {
		name     string
		content  WorkItemContentInputs
		activity WorkItemActivityInputs
		widget   string
		want     any
	}{
		{
			"custom fields",
			WorkItemContentInputs{CustomFields: []WorkItemCustomFieldValue{
				{CustomFieldID: 1, TextValue: new("Docs")},
				{CustomFieldID: 2, NumberValue: NullableOf(0.0)},
				{CustomFieldID: 3, DateValue: new("2026-01-31")},
				{CustomFieldID: 4, SelectedOptionIDs: []int64{7, 8}},
				{CustomFieldID: 5, TextValue: new("")},
				{CustomFieldID: 6, NumberValue: NullableNull[float64]()},
				{CustomFieldID: 7, DateValue: new("")},
				{CustomFieldID: 8, SelectedOptionIDs: []int64{}},
			}},
			WorkItemActivityInputs{},
			"customFieldsWidget",
			[]any{
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/1", "textValue": "Docs"},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/2", "numberValue": 0.0},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/3", "dateValue": "2026-01-31"},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/4", "selectedOptionIds": []any{
					"gid://gitlab/Issuables::CustomFieldSelectOption/7", "gid://gitlab/Issuables::CustomFieldSelectOption/8",
				}},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/5"},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/6"},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/7"},
				map[string]any{"customFieldId": "gid://gitlab/Issuables::CustomField/8"},
			},
		},
		{"dates rolled up", WorkItemContentInputs{DatesFixed: new(false)}, WorkItemActivityInputs{}, "startAndDueDateWidget", map[string]any{"isFixed": false}},
		{
			"award emoji",
			WorkItemContentInputs{},
			WorkItemActivityInputs{AwardEmoji: &WorkItemAwardEmoji{Action: "ADD", Name: "thumbsup"}},
			"awardEmojiWidget",
			map[string]any{"action": "ADD", "name": "thumbsup"},
		},
		{
			"every to-do",
			WorkItemContentInputs{},
			WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{Action: "MARK_AS_DONE"}},
			"currentUserTodosWidget",
			map[string]any{"action": "MARK_AS_DONE"},
		},
		{
			"one to-do",
			WorkItemContentInputs{},
			WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{Action: "MARK_AS_DONE", TodoID: new(int64(9))}},
			"currentUserTodosWidget",
			map[string]any{"action": "MARK_AS_DONE", "todoId": "gid://gitlab/Todo/9"},
		},
		{"unlock", WorkItemContentInputs{}, WorkItemActivityInputs{DiscussionLocked: new(false)}, "notesWidget", map[string]any{"discussionLocked": false}},
		{"unsubscribe", WorkItemContentInputs{}, WorkItemActivityInputs{Subscribed: new(false)}, "notificationsWidget", map[string]any{"subscribed": false}},
		{"estimate removed", WorkItemContentInputs{}, WorkItemActivityInputs{TimeEstimate: new("")}, "timeTrackingWidget", map[string]any{"timeEstimate": "0"}},
		{
			"time spent",
			WorkItemContentInputs{},
			WorkItemActivityInputs{TimeEstimate: new("2h"), Timelog: &WorkItemTimelog{TimeSpent: "1h 30m", SpentAt: "2026-01-02T03:04:05Z", Summary: "Review"}},
			"timeTrackingWidget",
			map[string]any{
				"timeEstimate": "2h",
				"timelog":      map[string]any{"timeSpent": "1h 30m", "spentAt": "2026-01-02T03:04:05Z", "summary": "Review"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			option := SendWorkItemInput(workItemParams(t, tc.content, tc.activity))
			input := sendWorkItemUpdate(t, &gl.UpdateWorkItemOptions{Title: new("Kept")}, option)
			if got := input[tc.widget]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.widget, got, tc.want)
			}
			if input["title"] != "Kept" || len(input) != 3 {
				t.Errorf("mutation input = %v, want the id, the title and the one widget", input)
			}
		})
	}
}

// TestSendWorkItemInput_WidgetClientGoSends_IsCompleted verifies a field is
// added to a widget client-go has already written rather than replacing it.
func TestSendWorkItemInput_WidgetClientGoSends_IsCompleted(t *testing.T) {
	due, err := ParseDateField("due_date", "2026-06-30")
	if err != nil {
		t.Fatalf("ParseDateField: %v", err)
	}
	params := workItemParams(t, WorkItemContentInputs{DatesFixed: new(true)}, WorkItemActivityInputs{})
	input := sendWorkItemUpdate(t, &gl.UpdateWorkItemOptions{DueDate: due}, SendWorkItemInput(params))
	want := map[string]any{"dueDate": "2026-06-30", "isFixed": true}
	if got := widgetOf(t, input, "startAndDueDateWidget"); !reflect.DeepEqual(got, want) {
		t.Errorf("startAndDueDateWidget = %v, want %v", got, want)
	}
}

// TestSendWorkItemInput_NothingGiven_IsNoOption verifies a call that gives
// none of the inputs is sent as client-go builds it.
func TestSendWorkItemInput_NothingGiven_IsNoOption(t *testing.T) {
	params := workItemParams(t, WorkItemContentInputs{CustomFields: []WorkItemCustomFieldValue{}}, WorkItemActivityInputs{})
	if SendWorkItemInput(params) != nil {
		t.Errorf("SendWorkItemInput(%v) returned an option, want none", params)
	}
}

// TestAddContentTo_CustomFields_GoAmongTheParamsOnlyWhenGiven verifies the
// widget of the custom fields is among the params of a call that names one,
// and is not there, empty, for a call that names none.
func TestAddContentTo_CustomFields_GoAmongTheParamsOnlyWhenGiven(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields []WorkItemCustomFieldValue
		want   bool
	}{
		{"left out", nil, false},
		{"an empty list", []WorkItemCustomFieldValue{}, false},
		{"one field", []WorkItemCustomFieldValue{{CustomFieldID: 1, TextValue: new("x")}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := UnmodeledParams{}
			if err := (WorkItemContentInputs{CustomFields: tc.fields}).AddContentTo(params, false); err != nil {
				t.Fatalf("AddContentTo: %v", err)
			}
			if _, got := params["customFieldsWidget"]; got != tc.want {
				t.Errorf("customFieldsWidget among the params = %t, want %t: %v", got, tc.want, params)
			}
		})
	}
}

// TestSendWorkItemInput_CannotBePlaced_FailsTheRequest verifies an input with
// no place in the mutation fails the request instead of being dropped.
func TestSendWorkItemInput_CannotBePlaced_FailsTheRequest(t *testing.T) {
	const body = `{"query":"mutation","variables":{"input":{"title":"T"}}}`
	req, err := retryablehttp.NewRequest(http.MethodPost, "https://gitlab.example.com/api/graphql", []byte(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if err = SendWorkItemInput(UnmodeledParams{"title[text]": "x"})(req); err == nil || !strings.Contains(err.Error(), "title[text]") {
		t.Errorf("error = %v, want one that names title[text]", err)
	}
	raw, err := req.BodyBytes()
	if err != nil {
		t.Fatalf("BodyBytes: %v", err)
	}
	if string(raw) != body {
		t.Errorf("the refused request was rewritten to %s, want %s", raw, body)
	}
}

// TestWorkItemInputs_Incomplete_AreRefused verifies what GitLab would refuse,
// ignore or read as something else is refused before any request, in words
// that name the input to send.
func TestWorkItemInputs_Incomplete_AreRefused(t *testing.T) {
	field := func(value WorkItemCustomFieldValue) WorkItemContentInputs {
		return WorkItemContentInputs{CustomFields: []WorkItemCustomFieldValue{value}}
	}
	cases := []struct {
		name     string
		content  WorkItemContentInputs
		dates    bool
		activity WorkItemActivityInputs
		want     string
	}{
		{"custom field with no ID", field(WorkItemCustomFieldValue{TextValue: new("x")}), false, WorkItemActivityInputs{}, "custom_fields[0].custom_field_id"},
		{"custom field with no value", field(WorkItemCustomFieldValue{CustomFieldID: 1}), false, WorkItemActivityInputs{}, "an empty one or a null number_value to remove what the field holds"},
		{"custom field with two values", field(WorkItemCustomFieldValue{CustomFieldID: 1, TextValue: new("x"), NumberValue: NullableOf(1.0)}), false, WorkItemActivityInputs{}, "takes one of text_value, number_value, date_value or selected_option_ids, got text_value and number_value"},
		{"custom field set and emptied", field(WorkItemCustomFieldValue{CustomFieldID: 1, SelectedOptionIDs: []int64{1}, TextValue: new("")}), false, WorkItemActivityInputs{}, "got text_value and selected_option_ids"},
		{"custom field with a bad date", field(WorkItemCustomFieldValue{CustomFieldID: 1, DateValue: new("2026-02-30")}), false, WorkItemActivityInputs{}, "custom_fields[0].date_value"},
		{"custom field with a bad option", field(WorkItemCustomFieldValue{CustomFieldID: 1, SelectedOptionIDs: []int64{0}}), false, WorkItemActivityInputs{}, "custom_fields[0].selected_option_ids"},
		{"rolled-up dates with a date", WorkItemContentInputs{DatesFixed: new(false)}, true, WorkItemActivityInputs{}, "send dates_fixed true, or leave it out, to set them"},
		{"emoji with no name", WorkItemContentInputs{}, false, WorkItemActivityInputs{AwardEmoji: &WorkItemAwardEmoji{Action: "ADD"}}, "award_emoji needs an action"},
		{"emoji with no action", WorkItemContentInputs{}, false, WorkItemActivityInputs{AwardEmoji: &WorkItemAwardEmoji{Name: "tada"}}, "award_emoji needs an action"},
		{"to-do with no action", WorkItemContentInputs{}, false, WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{TodoID: new(int64(1))}}, "current_user_todos needs an action"},
		{"added to-do with an ID", WorkItemContentInputs{}, false, WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{Action: "ADD", TodoID: new(int64(1))}}, "todo_id goes with the action MARK_AS_DONE"},
		{"negative to-do", WorkItemContentInputs{}, false, WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{Action: "MARK_AS_DONE", TodoID: new(int64(-1))}}, "current_user_todos.todo_id"},
		{"to-do zero, which is not every to-do", WorkItemContentInputs{}, false, WorkItemActivityInputs{CurrentUserTodos: &WorkItemTodoChange{Action: "MARK_AS_DONE", TodoID: new(int64(0))}}, "got 0: leave it out to mark every one on the item"},
		{"time spent left out", WorkItemContentInputs{}, false, WorkItemActivityInputs{Timelog: &WorkItemTimelog{Summary: "x"}}, "timelog.time_spent must start with a number"},
		{"time spent reset", WorkItemContentInputs{}, false, WorkItemActivityInputs{Timelog: &WorkItemTimelog{TimeSpent: ":reset"}}, "timelog.time_spent must start with a number"},
		{"time spent at no time", WorkItemContentInputs{}, false, WorkItemActivityInputs{Timelog: &WorkItemTimelog{TimeSpent: "1h", SpentAt: "yesterday"}}, "timelog.spent_at"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := UnmodeledParams{}
			err := tc.content.AddContentTo(params, tc.dates)
			if err == nil {
				err = tc.activity.AddActivityTo(params)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one holding %q", err, tc.want)
			}
		})
	}
}

// TestWorkItemCustomFieldValue_NumberValue_PublishesANumberOrNull verifies the
// schema offers the two answers the field reads, a number and a null, rather
// than the struct that tells them apart, and leaves the field optional.
func TestWorkItemCustomFieldValue_NumberValue_PublishesANumberOrNull(t *testing.T) {
	schema := buildSchemaForType(reflect.TypeFor[WorkItemCustomFieldValue]())
	properties, _ := schema["properties"].(map[string]any)
	number, _ := properties["number_value"].(map[string]any)
	if want := []any{"null", "number"}; !reflect.DeepEqual(number["type"], want) {
		t.Errorf("number_value publishes type %v, want %v", number["type"], want)
	}
	if want := []any{"custom_field_id"}; !reflect.DeepEqual(schema["required"], want) {
		t.Errorf("required = %v, want %v", schema["required"], want)
	}
}

// TestWorkItemInputOverrides_NameTheFieldsTheyConstrain verifies each closed
// list is published on the field that takes it.
func TestWorkItemInputOverrides_NameTheFieldsTheyConstrain(t *testing.T) {
	want := map[string]bool{"award_emoji.action": true, "current_user_todos.action": true, "timelog.spent_at": true}
	for _, override := range WorkItemActivityOverrides() {
		if !want[override.PropertyPath] {
			t.Errorf("override of %q, want none", override.PropertyPath)
		}
		delete(want, override.PropertyPath)
	}
	if len(want) != 0 {
		t.Errorf("no override of %v", want)
	}
}
