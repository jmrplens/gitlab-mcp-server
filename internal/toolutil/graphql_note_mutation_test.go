// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
)

// fakeGraphQL is a stub gl.GraphQLInterface that either fails with err or
// unmarshals body into the caller's response struct.
type fakeGraphQL struct {
	body string
	err  error
}

func (f fakeGraphQL) Do(_ gl.GraphQLQuery, response any, _ ...gl.RequestOptionFunc) (*gl.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return nil, json.Unmarshal([]byte(f.body), response)
}

// testNote is the note node shape used by the mutation helper tests.
type testNote struct {
	ID   string `json:"id"`
	Body string `json:"body"`
}

// TestExecGraphQLNoteMutation_Success verifies the happy path: the payload
// under the configured key is decoded and its note node returned, with no
// quick actions status for a body that named no command. GitLab answers such
// a body with a status all the same, empty, which is what the fixture sends.
func TestExecGraphQLNoteMutation_Success(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/7","body":"hi"},"errors":[],` +
		`"quickActionsStatus":{"commandNames":[],"commandsOnly":false,"messages":null,"errorMessages":null}}}}`}
	result, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", Hint: "hint", PayloadKey: "createNote", Query: "mutation {}",
	})
	if err != nil {
		t.Fatalf("ExecGraphQLNoteMutation error = %v, want nil", err)
	}
	if result.Note == nil || result.Note.ID != "gid://gitlab/Note/7" || result.Note.Body != "hi" {
		t.Errorf("note = %+v, want decoded node", result.Note)
	}
	if result.QuickActions != nil {
		t.Errorf("quick actions = %+v, want nil for a body that carried none", result.QuickActions)
	}
}

// TestGraphQLQuickActionsStatus_Output_ReadsTheEmptyStatusAsNone verifies
// which statuses reach a caller. GitLab builds one for every note on an item
// that supports quick actions, so the empty one it answers a body without a
// command with must read as none, while a status carrying any one of its four
// fields is a report and is published whole: each case sets exactly one, so
// no field can be dropped from the test without a case failing.
func TestGraphQLQuickActionsStatus_Output_ReadsTheEmptyStatusAsNone(t *testing.T) {
	tests := []struct {
		name   string
		status *graphQLQuickActionsStatus
		want   *QuickActionsStatusOutput
	}{
		{name: "no status", status: nil, want: nil},
		{name: "the empty status of a body without a command", status: &graphQLQuickActionsStatus{CommandNames: []string{}}, want: nil},
		{
			name:   "a command alone",
			status: &graphQLQuickActionsStatus{CommandNames: []string{"label"}},
			want:   &QuickActionsStatusOutput{CommandNames: []string{"label"}},
		},
		{
			name:   "a body of commands alone",
			status: &graphQLQuickActionsStatus{CommandsOnly: true},
			want:   &QuickActionsStatusOutput{CommandsOnly: true},
		},
		{
			name:   "a message alone",
			status: &graphQLQuickActionsStatus{Messages: []string{"Added ~bug label."}},
			want:   &QuickActionsStatusOutput{Messages: []string{"Added ~bug label."}},
		},
		{
			name:   "a failure alone",
			status: &graphQLQuickActionsStatus{ErrorMessages: []string{"Commands did not apply"}},
			want:   &QuickActionsStatusOutput{ErrorMessages: []string{"Commands did not apply"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.status.output(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("output() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestExecGraphQLNoteMutation_QuickActionsBesideTheNote verifies the status
// GitLab reports for a body mixing text and a quick action reaches the
// caller whole, every one of its four fields under its own name, beside the
// note GitLab kept.
func TestExecGraphQLNoteMutation_QuickActionsBesideTheNote(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/8","body":"text"},"errors":[],` +
		`"quickActionsStatus":{"commandNames":["label","assign"],"commandsOnly":false,"messages":["Added ~bug label."],"errorMessages":["Could not assign."]}}}}`}
	result, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", PayloadKey: "createNote",
	})
	if err != nil {
		t.Fatalf("ExecGraphQLNoteMutation error = %v, want nil", err)
	}
	if result.Note == nil || result.Note.ID != "gid://gitlab/Note/8" {
		t.Errorf("note = %+v, want the note GitLab kept", result.Note)
	}
	want := &QuickActionsStatusOutput{
		CommandNames:  []string{"label", "assign"},
		Messages:      []string{"Added ~bug label."},
		ErrorMessages: []string{"Could not assign."},
	}
	if !reflect.DeepEqual(result.QuickActions, want) {
		t.Errorf("quick actions = %+v, want %+v", result.QuickActions, want)
	}
}

// TestExecGraphQLNoteMutation_CommandsOnly_ReturnsTheStatusAndNoNote verifies
// the case the quick actions status exists for: a body holding only quick
// actions makes createNote run them and keep no note, which is a result and
// not the missing-note failure it used to be reported as.
func TestExecGraphQLNoteMutation_CommandsOnly_ReturnsTheStatusAndNoNote(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":{"note":null,"errors":[],` +
		`"quickActionsStatus":{"commandNames":["label"],"commandsOnly":true,"messages":["Added ~bug label."],"errorMessages":null}}}}`}
	result, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", PayloadKey: "createNote",
	})
	if err != nil {
		t.Fatalf("ExecGraphQLNoteMutation error = %v, want nil for a body of quick actions alone", err)
	}
	if result.Note != nil {
		t.Errorf("note = %+v, want nil: GitLab keeps no note for a body of quick actions alone", result.Note)
	}
	want := &QuickActionsStatusOutput{CommandNames: []string{"label"}, CommandsOnly: true, Messages: []string{"Added ~bug label."}}
	if !reflect.DeepEqual(result.QuickActions, want) {
		t.Errorf("quick actions = %+v, want %+v", result.QuickActions, want)
	}
}

// TestExecGraphQLNoteMutation_UpdateToCommandsOnly_SaysTheNoteWasDeleted
// verifies the one payload that carries neither a note nor a status nor an
// error: updateNote deletes a note whose new body holds only quick actions
// and says nothing more, so the error names that rather than claiming no note
// came back for an unknown reason.
func TestExecGraphQLNoteMutation_UpdateToCommandsOnly_SaysTheNoteWasDeleted(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"updateNote":{"note":null,"errors":[],"quickActionsStatus":null}}}`}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteUpdate", PayloadKey: "updateNote",
	})
	want := "epicNoteUpdate: GitLab deleted the note instead of editing it. " +
		"A new body holding only quick actions is run against the item the note is on and the note is removed, " +
		"and GitLab reports nothing about what the commands did, so read the item again to see what they changed"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// TestExecGraphQLNoteMutation_UpdateWithoutNote_FineGrainedSessionIsToldTheEditProbablyCommitted
// verifies the same payload answered to a fine-grained session. Work Item:
// Update grants update_note and not read_note, which the edited note needs,
// and GitLab checks the note only after the edit ran, so a token granted the
// one and not the other edits the note and gets it back null; the quick
// actions status beside it declares no fine-grained permission, so such a
// session never sees one. The payload is then either an edit GitLab made or a
// body of commands that deleted the note, and both ran, so the session is
// told the write probably committed, with the deletion named as the other
// reading, rather than that the note was deleted. A creation answered the
// same way is told the note was probably created, with a body of commands
// alone as the other reading: from GitLab 19.6, which declares the namespace
// the epic is resolved through, a grant passes createNote without the read the
// note it made needs.
func TestExecGraphQLNoteMutation_UpdateWithoutNote_FineGrainedSessionIsToldTheEditProbablyCommitted(t *testing.T) {
	authority := finegrained.Unevaluated(&finegrained.Table{Version: "19.4.1-ee"}, finegrained.FallbackNone, "")
	gql := fakeGraphQL{body: `{"data":{"updateNote":{"note":null,"errors":[],"quickActionsStatus":null}}}`}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteUpdate", PayloadKey: "updateNote", Authority: authority,
	})
	if !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Fatalf("err = %v, want an unconfirmed write", err)
	}
	const opening = "epicNoteUpdate: GitLab answered without the note this write returns."
	const deletion = " If the new body held only quick actions, GitLab ran them and deleted the note instead of editing it: " +
		"a fine-grained token is not shown the quick actions status that tells the two apart, so read the item again either way."
	if !strings.HasPrefix(err.Error(), opening) || !strings.HasSuffix(err.Error(), deletion) {
		t.Errorf("err = %q, want it to open with %q and end with %q", err, opening, deletion)
	}

	created := fakeGraphQL{body: `{"data":{"createNote":{"note":null,"errors":[],"quickActionsStatus":null}}}`}
	_, err = ExecGraphQLNoteMutation[testNote](context.Background(), created, GraphQLNoteMutation{
		Op: "epicNoteCreate", PayloadKey: "createNote", Authority: authority,
	})
	if !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
		t.Fatalf("creation err = %v, want an unconfirmed write", err)
	}
	const createdOpening = "epicNoteCreate: GitLab answered without the note this write returns."
	const commands = " If the body held only quick actions, GitLab ran them and kept no note: " +
		"a fine-grained token is not shown the quick actions status that tells the two apart, so read the item again either way."
	if !strings.HasPrefix(err.Error(), createdOpening) || !strings.HasSuffix(err.Error(), commands) {
		t.Errorf("creation err = %q, want it to open with %q and end with %q", err, createdOpening, commands)
	}
}

// TestExecGraphQLNoteMutation_TopLevelRefusal_IsReportedAsTheRefusal verifies
// a refusal GitLab answers at the top level, with HTTP 200 and a null
// payload, is reported as GitLab's own message. Without it the null payload
// read as an update to quick actions alone, and as a missing note before
// that.
func TestExecGraphQLNoteMutation_TopLevelRefusal_IsReportedAsTheRefusal(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"updateNote":null},"errors":[{"message":"The resource that you are attempting to access does not exist"}]}`}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteUpdate", PayloadKey: "updateNote",
	})
	want := "epicNoteUpdate GraphQL errors: The resource that you are attempting to access does not exist"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// TestExecGraphQLNoteMutation_NullPayloadWithoutErrors_NamesTheMissingPayload
// verifies an answer with neither a payload nor a top-level error, which no
// GitLab sends on purpose, is reported as that rather than read as anything
// a payload would have meant.
func TestExecGraphQLNoteMutation_NullPayloadWithoutErrors_NamesTheMissingPayload(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{}}`}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteUpdate", PayloadKey: "updateNote",
	})
	if err == nil || err.Error() != "epicNoteUpdate: GitLab answered with no updateNote payload" {
		t.Errorf("err = %v, want the missing payload named", err)
	}
}

// TestExecGraphQLNoteMutation_KeptNoteWithAFailedCommand_IsAResult verifies
// the one payload error that is not a refusal: createNote saves the note
// before it applies the commands and adds a command's failure to the note's
// errors afterwards, prefixed with the attribute it validated. The note
// exists, so it is returned with the status that says what failed.
func TestExecGraphQLNoteMutation_KeptNoteWithAFailedCommand_IsAResult(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/9","body":"text"},` +
		`"errors":["Validation Cannot add more than 2 labels to a work item."],` +
		`"quickActionsStatus":{"commandNames":["label"],"commandsOnly":false,"messages":null,"errorMessages":["Cannot add more than 2 labels to a work item."]}}}}`}
	result, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", PayloadKey: "createNote",
	})
	if err != nil {
		t.Fatalf("ExecGraphQLNoteMutation error = %v, want the kept note returned", err)
	}
	if result.Note == nil || result.Note.ID != "gid://gitlab/Note/9" {
		t.Errorf("note = %+v, want the note GitLab kept", result.Note)
	}
	if result.QuickActions == nil || len(result.QuickActions.ErrorMessages) != 1 {
		t.Errorf("quick actions = %+v, want the failure GitLab reported", result.QuickActions)
	}
}

// TestExecGraphQLNoteMutation_PayloadErrors_AreRefusals verifies every other
// shape of payload error stays the refusal it was: without a note, beside a
// note the status says nothing about, and beside a note where the status
// accounts for one error of two.
func TestExecGraphQLNoteMutation_PayloadErrors_AreRefusals(t *testing.T) {
	for _, testCase := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "no note",
			body: `{"data":{"updateNote":{"note":null,"errors":["not allowed","second"]}}}`,
			want: "epicNoteUpdate: not allowed",
		},
		{
			name: "a note and no status",
			body: `{"data":{"updateNote":{"note":{"id":"gid://gitlab/Note/1"},"errors":["Note is too long"],"quickActionsStatus":null}}}`,
			want: "epicNoteUpdate: Note is too long",
		},
		{
			name: "a note and a status with no failure",
			body: `{"data":{"updateNote":{"note":{"id":"gid://gitlab/Note/1"},"errors":["Note is too long"],"quickActionsStatus":{"commandsOnly":false,"errorMessages":[]}}}}`,
			want: "epicNoteUpdate: Note is too long",
		},
		{
			name: "a note and a status accounting for one error of two",
			body: `{"data":{"updateNote":{"note":{"id":"gid://gitlab/Note/1"},"errors":["Validation label failed","Note is too long"],` +
				`"quickActionsStatus":{"commandsOnly":false,"errorMessages":["label failed"]}}}}`,
			want: "epicNoteUpdate: Validation label failed",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ExecGraphQLNoteMutation[testNote](context.Background(), fakeGraphQL{body: testCase.body}, GraphQLNoteMutation{
				Op: "epicNoteUpdate", PayloadKey: "updateNote",
			})
			if err == nil || err.Error() != testCase.want {
				t.Errorf("err = %v, want %q", err, testCase.want)
			}
		})
	}
}

// TestExecGraphQLNoteMutation_CommandsOnlyBodyWhoseUpdateFailed_IsARefusal
// verifies the one payload error the kept-note exception must not reach
// although every other condition of it holds, which is a real GitLab answer:
// a body of commands alone whose update fails. Notes::CreateService
// #do_commands adds the failure to the note's errors under :validation and to
// the status, and the note, holding only commands, is never saved, so
// createNote answers with no note, the error, and a status reporting the same
// failure. Only the missing note tells it apart from a kept note whose command
// failed. GitLab ran nothing and kept nothing, which is a refusal; reading it
// as a result would publish the status's messages, which GitLab writes before
// it tries the update, as commands that applied.
func TestExecGraphQLNoteMutation_CommandsOnlyBodyWhoseUpdateFailed_IsARefusal(t *testing.T) {
	body := `{"data":{"createNote":{"note":null,"errors":["Validation X"],` +
		`"quickActionsStatus":{"commandNames":["label"],"commandsOnly":true,"messages":["Added ~bug label."],"errorMessages":["X"]}}}}`

	result, err := ExecGraphQLNoteMutation[testNote](context.Background(), fakeGraphQL{body: body}, GraphQLNoteMutation{
		Op: "epicNoteCreate", PayloadKey: "createNote",
	})

	if err == nil || err.Error() != "epicNoteCreate: Validation X" {
		t.Errorf("err = %v, want the refusal %q", err, "epicNoteCreate: Validation X")
	}
	if result.Note != nil || result.QuickActions != nil {
		t.Errorf("result = %+v, want nothing beside the refusal", result)
	}
}

// TestQuickActionFailuresOnly_EveryErrorMustBeAFailureTheStatusReports
// verifies the test the kept-note exception rests on, one condition at a
// time: an empty status message is no evidence (containment of the empty
// string is true of everything), and every payload error has to be matched,
// not just one.
func TestQuickActionFailuresOnly_EveryErrorMustBeAFailureTheStatusReports(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		errors []string
		status *QuickActionsStatusOutput
		want   bool
	}{
		{name: "no status", errors: []string{"x"}, status: nil, want: false},
		{name: "a status with no failure", errors: []string{"x"}, status: &QuickActionsStatusOutput{}, want: false},
		{name: "an empty failure matches nothing", errors: []string{"x"}, status: &QuickActionsStatusOutput{ErrorMessages: []string{""}}, want: false},
		{name: "a failure the error does not contain", errors: []string{"Validation x"}, status: &QuickActionsStatusOutput{ErrorMessages: []string{"y"}}, want: false},
		{name: "every error contains a failure", errors: []string{"Validation x", "Validation y"}, status: &QuickActionsStatusOutput{ErrorMessages: []string{"y", "x"}}, want: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := quickActionFailuresOnly(testCase.errors, testCase.status); got != testCase.want {
				t.Errorf("quickActionFailuresOnly(%q, %+v) = %t, want %t", testCase.errors, testCase.status, got, testCase.want)
			}
		})
	}
}

// TestGraphQLQuickActionsStatusSelection_SelectsEveryFieldTheDecoderReads
// verifies the selection and the decoder name the same four fields, so a
// document that concatenates the one never leaves a field of the other
// empty.
func TestGraphQLQuickActionsStatusSelection_SelectsEveryFieldTheDecoderReads(t *testing.T) {
	decoder := reflect.TypeFor[graphQLQuickActionsStatus]()
	for field := range decoder.Fields() {
		name := field.Tag.Get("json")
		if !strings.Contains(GraphQLQuickActionsStatusSelection, " "+name+" ") {
			t.Errorf("GraphQLQuickActionsStatusSelection = %q, which does not select %q", GraphQLQuickActionsStatusSelection, name)
		}
	}
}

// TestExecGraphQLNoteMutation_TransportError verifies transport errors are
// wrapped with the operation name and without the hint, which explains a
// refusal and not a request GitLab never answered.
func TestExecGraphQLNoteMutation_TransportError(t *testing.T) {
	gql := fakeGraphQL{err: errors.New("boom")}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", Hint: "check the license", PayloadKey: "createNote",
	})
	if err == nil || !strings.Contains(err.Error(), "epicNoteCreate") || strings.Contains(err.Error(), "check the license") {
		t.Errorf("err = %v, want it wrapped with the op and no hint", err)
	}
}

// TestExecGraphQLNote_RefusalThatNamesNoCause_CarriesTheHint verifies that
// both helpers add the caller's hint to the one refusal GitLab gives no cause
// for.
func TestExecGraphQLNote_RefusalThatNamesNoCause_CarriesTheHint(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":null,"destroyNote":null},"errors":[{"message":"` + GraphQLResourceUnavailable + `"}]}`}
	_, createErr := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicNoteCreate", Hint: "check the license", PayloadKey: "createNote",
	})
	destroyErr := ExecGraphQLDestroyNote(context.Background(), gql, "epicNoteDelete", "check the license", "mutation {}", "gid://gitlab/Note/7")
	for name, err := range map[string]error{"create": createErr, "destroy": destroyErr} {
		t.Run(name, func(t *testing.T) {
			if err == nil || !strings.HasSuffix(err.Error(), GraphQLResourceUnavailable+". Suggestion: check the license") {
				t.Errorf("err = %v, want GitLab's sentence and the hint", err)
			}
		})
	}
}

// TestExecGraphQLNoteMutation_NoNote verifies a createNote payload with no
// note, no error and no quick actions status, which GitLab sends for no body
// it documents, stays "op: no note returned" rather than borrowing the
// deletion reading that belongs to updateNote alone.
func TestExecGraphQLNoteMutation_NoNote(t *testing.T) {
	gql := fakeGraphQL{body: `{"data":{"createNote":{"note":null,"errors":[]}}}`}
	_, err := ExecGraphQLNoteMutation[testNote](context.Background(), gql, GraphQLNoteMutation{
		Op: "epicDiscussionCreate", PayloadKey: "createNote",
	})
	if err == nil || err.Error() != "epicDiscussionCreate: no note returned" {
		t.Errorf("err = %v, want no-note error", err)
	}
}

// TestExecGraphQLDestroyNote_TopLevelRefusal_IsNotASuccess verifies the
// defect the top-level check closes: a delete GitLab refuses answers HTTP 200
// with a null payload and a top-level error, and the helper used to read the
// absent payload errors as a successful delete.
func TestExecGraphQLDestroyNote_TopLevelRefusal_IsNotASuccess(t *testing.T) {
	refused := fakeGraphQL{body: `{"data":{"destroyNote":null},"errors":[{"message":"The resource that you are attempting to access does not exist"}]}`}
	err := ExecGraphQLDestroyNote(context.Background(), refused, "epicNoteDelete", "hint", "mutation {}", "gid://gitlab/Note/7")
	want := "epicNoteDelete GraphQL errors: The resource that you are attempting to access does not exist"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}

	empty := fakeGraphQL{body: `{"data":{}}`}
	err = ExecGraphQLDestroyNote(context.Background(), empty, "epicNoteDelete", "hint", "mutation {}", "gid://gitlab/Note/7")
	if err == nil || err.Error() != "epicNoteDelete: GitLab answered with no destroyNote payload" {
		t.Errorf("err = %v, want the missing payload named", err)
	}
}

// TestExecGraphQLDestroyNote covers the destroy helper: success, transport
// error wrapping, and mutation payload error surfacing.
func TestExecGraphQLDestroyNote(t *testing.T) {
	ok := fakeGraphQL{body: `{"data":{"destroyNote":{"errors":[]}}}`}
	if err := ExecGraphQLDestroyNote(context.Background(), ok, "epicNoteDelete", "hint", "mutation {}", "gid://gitlab/Note/7"); err != nil {
		t.Errorf("success case err = %v, want nil", err)
	}

	boom := fakeGraphQL{err: errors.New("boom")}
	err := ExecGraphQLDestroyNote(context.Background(), boom, "epicNoteDelete", "verify note_id", "mutation {}", "gid://gitlab/Note/7")
	if err == nil || !strings.Contains(err.Error(), "epicNoteDelete") || strings.Contains(err.Error(), "verify note_id") {
		t.Errorf("transport err = %v, want it wrapped with the op and no hint", err)
	}

	denied := fakeGraphQL{body: `{"data":{"destroyNote":{"errors":["forbidden"]}}}`}
	err = ExecGraphQLDestroyNote(context.Background(), denied, "epicNoteDelete", "hint", "mutation {}", "gid://gitlab/Note/7")
	if err == nil || err.Error() != "epicNoteDelete: forbidden" {
		t.Errorf("mutation err = %v, want %q", err, "epicNoteDelete: forbidden")
	}
}
