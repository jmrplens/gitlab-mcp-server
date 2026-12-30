// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_inputs.go holds the inputs of a work item's creation and update
// that client-go has no field for and that the work item and the epic actions
// share, and the request option that writes them, and any other such input,
// into the mutation client-go builds.

package toolutil

import (
	"errors"
	"fmt"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// WorkItemContentInputs are the inputs a creation and an update both take.
//
// GitLab saves neither for a caller who may not set the metadata of the item
// and answers the write as a success, so each description says so.
//
// An input that arrived by GitLab 18.9 names no release, here and beside it:
// both mutations answer with the WorkItem.features that release added, so an
// older GitLab refuses the write whatever it carries.
type WorkItemContentInputs struct {
	CustomFields []WorkItemCustomFieldValue `json:"custom_fields,omitempty" tier:"premium" jsonschema:"Values to set in custom fields, one entry per field. A field not listed keeps its value. Send the value under the key of the field's own type: GitLab reads no other and empties the field instead. Ignored without an error when the token's user may not edit the item's metadata"`
	DatesFixed   *bool                      `json:"dates_fixed,omitempty" tier:"premium" jsonschema:"true keeps the start and due dates as they are set. false has GitLab derive both from the child items and the milestone, and is refused beside start_date or due_date. Sending a date fixes it already. Ignored without an error when the token's user may not edit the item's metadata"`
}

// WorkItemCustomFieldValue is the value of one custom field. An empty one,
// null for a number, removes what the field holds.
type WorkItemCustomFieldValue struct {
	CustomFieldID     int64             `json:"custom_field_id" jsonschema:"Numeric ID of the custom field,required"`
	TextValue         *string           `json:"text_value,omitempty" jsonschema:"Value of a text field. An empty string removes it"`
	NumberValue       Nullable[float64] `json:"number_value,omitzero" jsonschema:"Value of a number field, 0 included. Pass null to remove it"`
	DateValue         *string           `json:"date_value,omitempty" jsonschema:"Value of a date field (YYYY-MM-DD). An empty string removes it"`
	SelectedOptionIDs []int64           `json:"selected_option_ids,omitempty" jsonschema:"Numeric IDs of the options to select in a select field. Replaces the current selection, and an empty array [] removes it"`
}

// WorkItemActivityInputs are the inputs only an update takes: what the
// token's user does on the item, and its time tracking.
//
// GitLab runs each of them for a caller it allows and leaves it out for any
// other without saying so, which the descriptions carry. The to-dos are the
// exception: whoever reads the item may change their own on it.
type WorkItemActivityInputs struct {
	AwardEmoji       *WorkItemAwardEmoji `json:"award_emoji,omitempty" jsonschema:"Adds, removes or toggles an emoji reaction of the token's user. Ignored without an error when the user may not react. Change a thumbs up in a call of its own: GitLab 19.7 answers 500 and saves nothing when the same call changes the title, the description, the confidentiality or the time estimate"`
	CurrentUserTodos *WorkItemTodoChange `json:"current_user_todos,omitempty" jsonschema:"Adds a to-do on the item for the token's user, or marks the user's to-dos on it as done"`
	DiscussionLocked *bool               `json:"discussion_locked,omitempty" jsonschema:"true limits comments to project or group members, false opens them again. Ignored without an error when the token's user may not edit the item's metadata"`
	Subscribed       *bool               `json:"subscribed,omitempty" jsonschema:"Whether the token's user gets notifications of the item. Ignored without an error when the user may not subscribe"`
	TimeEstimate     *string             `json:"time_estimate,omitempty" jsonschema:"Estimate in GitLab's human format, e.g. 1h 30m. Replaces the current one, and an empty string removes it. A plain number is read as seconds. Ignored without an error when the token's user may not edit the item's metadata"`
	Timelog          *WorkItemTimelog    `json:"timelog,omitempty" jsonschema:"Time spent to add to what is already logged. Ignored without an error when the token's user may not edit the item's metadata"`
}

// WorkItemAwardEmoji is one change of the caller's reactions.
type WorkItemAwardEmoji struct {
	Action string `json:"action" jsonschema:"ADD, REMOVE or TOGGLE,required"`
	Name   string `json:"name" jsonschema:"Emoji name without colons, e.g. thumbsup,required"`
}

// The two things an update can do with the caller's to-dos.
const (
	workItemTodoAdd  = "ADD"
	workItemTodoDone = "MARK_AS_DONE"
)

// noTimeEstimate is the estimate GitLab reads as none. It refuses an empty
// one as badly formatted.
const noTimeEstimate = "0"

// WorkItemTodoChange is one change of the caller's to-dos on an item.
type WorkItemTodoChange struct {
	Action string `json:"action" jsonschema:"ADD or MARK_AS_DONE,required"`
	TodoID *int64 `json:"todo_id,omitempty" jsonschema:"Numeric ID of the to-do to mark as done. Without it every pending to-do of the user on the item is marked. An ID that is not one of those changes nothing, with no error. Refused with ADD"`
}

// WorkItemTimelog is one entry of time spent.
type WorkItemTimelog struct {
	TimeSpent string `json:"time_spent" jsonschema:"Time to add in GitLab's human format, starting with a number, e.g. 1h 30m,required"`
	SpentAt   string `json:"spent_at,omitempty" jsonschema:"When the time was spent (ISO 8601). Now when left out"`
	Summary   string `json:"summary,omitempty" jsonschema:"What the time was spent on"`
}

// errDatesFixedAndSet refuses a date beside the switch that has GitLab derive
// it, which would drop the date without a word.
var errDatesFixedAndSet = errors.New("dates_fixed false has GitLab derive both dates, so start_date and due_date cannot be sent with it: send dates_fixed true, or leave it out, to set them")

// errNoTimeSpent refuses a time spent GitLab would refuse, and the one word
// it reads as the removal of all the time logged, which is not what an entry
// of time spent asks for.
var errNoTimeSpent = errors.New("timelog.time_spent must start with a number, such as 1h 30m: it adds to the time already logged and never removes it")

// AddContentTo puts the inputs among the params of the mutation, refusing one
// that is incomplete. datesGiven reports whether the call sets or removes a
// date.
func (in WorkItemContentInputs) AddContentTo(params UnmodeledParams, datesGiven bool) error {
	if in.DatesFixed != nil && !*in.DatesFixed && datesGiven {
		return errDatesFixedAndSet
	}
	params["startAndDueDateWidget[isFixed]"] = in.DatesFixed
	fields := make([]map[string]any, len(in.CustomFields))
	for i, field := range in.CustomFields {
		var err error
		if fields[i], err = field.encode(fmt.Sprintf("custom_fields[%d]", i)); err != nil {
			return err
		}
	}
	if len(fields) > 0 {
		params["customFieldsWidget"] = fields
	}
	return nil
}

// encode is the entry as GitLab takes it, with no value at all for a removal.
// name is where the entry stands in the input, for a refusal.
func (v WorkItemCustomFieldValue) encode(name string) (map[string]any, error) {
	if v.CustomFieldID <= 0 {
		return nil, fmt.Errorf("%s.custom_field_id must be the numeric ID of a custom field, got %d", name, v.CustomFieldID)
	}
	entry := map[string]any{"customFieldId": FormatGID("Issuables::CustomField", v.CustomFieldID)}
	var given []string
	if v.TextValue != nil {
		given = append(given, "text_value")
		if *v.TextValue != "" {
			entry["textValue"] = *v.TextValue
		}
	}
	if !v.NumberValue.IsZero() {
		given = append(given, "number_value")
		if number := v.NumberValue.Ptr(); number != nil {
			entry["numberValue"] = *number
		}
	}
	if v.DateValue != nil {
		given = append(given, "date_value")
		if *v.DateValue != "" {
			date, err := ParseDateField(name+".date_value", *v.DateValue)
			if err != nil {
				return nil, err
			}
			entry["dateValue"] = date
		}
	}
	if v.SelectedOptionIDs != nil {
		given = append(given, "selected_option_ids")
		if err := CheckWorkItemIDList(name+".selected_option_ids", v.SelectedOptionIDs); err != nil {
			return nil, err
		}
		if len(v.SelectedOptionIDs) > 0 {
			entry["selectedOptionIds"] = FormatGIDs("Issuables::CustomFieldSelectOption", v.SelectedOptionIDs)
		}
	}
	if len(given) == 0 {
		return nil, fmt.Errorf("%s names no value: send text_value, number_value, date_value or selected_option_ids, an empty one or a null number_value to remove what the field holds", name)
	}
	if len(given) > 1 {
		return nil, fmt.Errorf("%s takes one of text_value, number_value, date_value or selected_option_ids, got %s", name, strings.Join(given, " and "))
	}
	return entry, nil
}

// FormatGIDs is the global ID of each of ids, all of one type.
func FormatGIDs(typeName string, ids []int64) []string {
	gids := make([]string, len(ids))
	for i, id := range ids {
		gids[i] = FormatGID(typeName, id)
	}
	return gids
}

// AddActivityTo puts the inputs among the params of the mutation, refusing
// one that is incomplete.
func (in WorkItemActivityInputs) AddActivityTo(params UnmodeledParams) error {
	if emoji := in.AwardEmoji; emoji != nil {
		if emoji.Action == "" || emoji.Name == "" {
			return errors.New("award_emoji needs an action, ADD, REMOVE or TOGGLE, and the name of an emoji, such as thumbsup")
		}
		params["awardEmojiWidget[action]"] = emoji.Action
		params["awardEmojiWidget[name]"] = emoji.Name
	}
	if err := in.CurrentUserTodos.addTo(params); err != nil {
		return err
	}
	params["notesWidget[discussionLocked]"] = in.DiscussionLocked
	params["notificationsWidget[subscribed]"] = in.Subscribed
	estimate := in.TimeEstimate
	if estimate != nil && *estimate == "" {
		estimate = new(noTimeEstimate)
	}
	params["timeTrackingWidget[timeEstimate]"] = estimate
	return in.Timelog.addTo(params)
}

// addTo puts the change of the to-dos among params, nothing for none.
func (c *WorkItemTodoChange) addTo(params UnmodeledParams) error {
	if c == nil {
		return nil
	}
	if c.Action == "" {
		return errors.New("current_user_todos needs an action, ADD or MARK_AS_DONE")
	}
	params["currentUserTodosWidget[action]"] = c.Action
	if c.TodoID == nil {
		return nil
	}
	// GitLab adds the to-do and drops the ID, which reads as if it had been
	// used.
	if c.Action == workItemTodoAdd {
		return errors.New("current_user_todos.todo_id goes with the action MARK_AS_DONE: leave it out to add a to-do")
	}
	// Read as left out, a zero would mark every to-do on the item as done.
	if *c.TodoID <= 0 {
		return fmt.Errorf("current_user_todos.todo_id must be the numeric ID of a to-do, got %d: leave it out to mark every one on the item", *c.TodoID)
	}
	params["currentUserTodosWidget[todoId]"] = FormatGID("Todo", *c.TodoID)
	return nil
}

// addTo puts the time spent among params, nothing for none.
func (l *WorkItemTimelog) addTo(params UnmodeledParams) error {
	if l == nil {
		return nil
	}
	if strings.IndexAny(l.TimeSpent, "0123456789") != 0 {
		return errNoTimeSpent
	}
	var spentAt *time.Time
	if err := ParseTimeInputs(TimeInput{Field: "timelog.spent_at", Value: l.SpentAt, Dest: &spentAt}); err != nil {
		return err
	}
	params["timeTrackingWidget[timelog][timeSpent]"] = l.TimeSpent
	params["timeTrackingWidget[timelog][spentAt]"] = spentAt
	params["timeTrackingWidget[timelog][summary]"] = l.Summary
	return nil
}

// WorkItemActivityOverrides publishes the closed lists and the format of the
// inputs [WorkItemActivityInputs] adds to an update.
func WorkItemActivityOverrides() []InputSchemaOverride {
	return []InputSchemaOverride{
		SchemaEnumOverride("award_emoji.action", "ADD", "REMOVE", "TOGGLE"),
		SchemaEnumOverride("current_user_todos.action", workItemTodoAdd, workItemTodoDone),
		SchemaFormatOverride("timelog.spent_at", formatDateTime),
	}
}

// SendWorkItemInput returns the request option that adds params to the input
// of the work item mutation client-go has built, or nil when the caller gave
// none.
//
// A key is spelled as GitLab spells the field of WorkItemCreateInput or
// WorkItemUpdateInput, with brackets for one of a widget:
// `confidential`, or `severityWidget[severity]`. A widget client-go sends
// already keeps what it holds. A value the caller left out is not sent, by
// the rule [UnmodeledParams] states.
//
// The option reaches the global-ID lookup client-go sends before an update as
// well, whose variables carry no input, and leaves it as it is.
func SendWorkItemInput(params UnmodeledParams) gl.RequestOptionFunc {
	given := withoutUngiven(params)
	if len(given) == 0 {
		return nil
	}
	return editWorkItemInput(func(input map[string]any) error {
		if err := placeParams(input, given); err != nil {
			return fmt.Errorf("add to the work item mutation: %w", err)
		}
		return nil
	})
}
