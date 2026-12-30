// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// write_result_test.go holds the add and the edit of a project member to what
// GitLab answers when it does not answer with the member: a change an
// administrator has to approve, several members added in one call, and a call
// GitLab did not run in full.
package members

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const queuedMessage = "Request queued for administrator approval."

// writeCall runs one write action through its route against an instance that
// answers every request with status and body.
func writeCall(t *testing.T, tool string, params map[string]any, status int, body string) (toolutil.ActionSpec, any, error) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, status, body)
	}))
	spec := memberSpecsByTool(t, ActionSpecs(client))[tool]
	args := map[string]any{"project_id": "42", "access_level": 30}
	maps.Copy(args, params)
	result, err := spec.Route.Handler(t.Context(), args)
	return spec, result, err
}

// servedObject returns the structured content of a result, held to the output
// schema the action publishes.
func servedObject(t *testing.T, spec toolutil.ActionSpec, result any) map[string]any {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal the result: %v", err)
	}
	var object map[string]any
	if err = json.Unmarshal(data, &object); err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	published, err := json.Marshal(spec.Route.OutputSchema)
	if err != nil {
		t.Fatalf("marshal the output schema: %v", err)
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(published, &schema); err != nil {
		t.Fatalf("decode the output schema: %v", err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve the output schema: %v", err)
	}
	if err = resolved.Validate(object); err != nil {
		t.Errorf("the result does not satisfy the published output schema: %v\n%s", err, data)
	}
	return object
}

// TestMemberWrites_AnsweredWithoutTheMember_AreNotReportedAsAMember verifies
// that an answer holding no member is published as what it is. The SDK decodes
// each of them into a member with every field at its zero, which the add and
// the edit used to report as a member of ID 0.
func TestMemberWrites_AnsweredWithoutTheMember_AreNotReportedAsAMember(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		params map[string]any
		status int
		body   string
		want   string
		queued map[string]any
	}{
		{
			name: "one user queued", tool: "gitlab_project_member_add", params: map[string]any{"user_id": 10},
			status: http.StatusAccepted, body: `{"message":{"alice":"` + queuedMessage + `"}}`,
			want: "pending_approval", queued: map[string]any{"alice": queuedMessage},
		},
		{
			name: "an edit queued", tool: "gitlab_project_member_edit", params: map[string]any{"user_id": 10},
			status: http.StatusAccepted, body: `{"message":{"alice":"` + queuedMessage + `"}}`,
			want: "pending_approval", queued: map[string]any{"alice": queuedMessage},
		},
		{
			name: "one of several users queued", tool: "gitlab_project_member_add", params: map[string]any{"username": "alice,bruno"},
			status: http.StatusCreated, body: `{"queued_users":{"bruno":"` + queuedMessage + `"},"status":"success"}`,
			want: "pending_approval", queued: map[string]any{"bruno": queuedMessage},
		},
		{
			name: "several users added", tool: "gitlab_project_member_add", params: map[string]any{"username": "alice,bruno"},
			status: http.StatusCreated, body: `{"status":"success"}`,
			want: "success",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, result, err := writeCall(t, tc.tool, tc.params, tc.status, tc.body)
			if err != nil {
				t.Fatalf("%s error = %v, want GitLab's answer reported", tc.tool, err)
			}
			got := servedObject(t, spec, result)
			want := map[string]any{"status": tc.want}
			if tc.queued != nil {
				want["queued_users"] = tc.queued
			}
			if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, want); gotJSON != wantJSON {
				t.Errorf("result = %s, want %s and no member", gotJSON, wantJSON)
			}
		})
	}
}

// TestMemberWrites_AnsweredWithTheMember_CarryItAndTheStatus verifies that a
// change GitLab applied keeps the shape it had, the member's own fields at the
// top level, with the status beside them.
func TestMemberWrites_AnsweredWithTheMember_CarryItAndTheStatus(t *testing.T) {
	for _, tool := range []string{"gitlab_project_member_add", "gitlab_project_member_edit"} {
		t.Run(tool, func(t *testing.T) {
			spec, result, err := writeCall(t, tool, map[string]any{"user_id": 10}, http.StatusOK, actionSpecMemberJSON)
			if err != nil {
				t.Fatalf("%s error = %v", tool, err)
			}
			want := map[string]any{
				"status": "success", "id": 10, "username": "alice", "name": "Alice", "state": "active", "locked": false,
				"access_level": 30, "web_url": "https://gitlab.example.com/alice",
			}
			if got, wantJSON := mustJSON(t, servedObject(t, spec, result)), mustJSON(t, want); got != wantJSON {
				t.Errorf("result = %s, want %s", got, wantJSON)
			}
		})
	}
}

// TestMemberWrites_NotRunInFull_AreErrors verifies that the answers which say
// or show that a change was not made are errors, whatever their HTTP status:
// GitLab answers a call adding several users with 201 even when it refused
// some of them.
func TestMemberWrites_NotRunInFull_AreErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   []string
		absent string
	}{
		{
			name:   "the whole call refused",
			body:   `{"message":"There are not enough available seats.","reason":"seat_limit_exceeded_error","status":"error"}`,
			want:   []string{"memberAdd: ", "added nobody: There are not enough available seats"},
			absent: "may have been added",
		},
		{name: "queued without a user", status: http.StatusAccepted, body: `{}`, want: []string{"memberAdd: ", "without the member", "project.members"}},
		{name: "queued and null", status: http.StatusAccepted, body: `null`, want: []string{"without the member"}},
		{
			name: "a user refused",
			body: `{"message":"bruno: Access level is not included in the list","status":"error"}`,
			want: []string{"memberAdd: ", "bruno: Access level is not included in the list", "may have been added", "project.members"},
		},
		{
			name: "one refused and another queued",
			body: `{"queued_users":{"dana":"` + queuedMessage + `","carla":"` + queuedMessage + `"},"message":"bruno: refused","status":"error"}`,
			want: []string{"bruno: refused", "Waiting for an administrator's approval: carla, dana."},
		},
		{name: "neither a member nor a status", body: `{}`, want: []string{"memberAdd: ", "without the member", "project.members"}},
		{name: "null", body: `null`, want: []string{"without the member"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, result, err := writeCall(t, "gitlab_project_member_add", map[string]any{"username": "alice,bruno"}, cmp.Or(tc.status, http.StatusCreated), tc.body)
			if err == nil {
				t.Fatalf("result = %+v, want an error", result)
			}
			if tc.absent != "" && strings.Contains(err.Error(), tc.absent) {
				t.Errorf("error = %q, want it not to hold %q", err, tc.absent)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to hold %q", err, want)
				}
			}
		})
	}
}

// TestMemberWrites_AnAnswerOfAnotherShape_IsReported verifies that an answer
// without the member whose own keys do not decode is an error naming the
// operation, on the queued answer and on the other one.
func TestMemberWrites_AnAnswerOfAnotherShape_IsReported(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "queued", status: http.StatusAccepted, body: `{"message":[1]}`},
		{name: "several users", status: http.StatusCreated, body: `{"status":{"code":1}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := writeCall(t, "gitlab_project_member_edit", map[string]any{"user_id": 10}, tc.status, tc.body)
			if err == nil || !strings.HasPrefix(err.Error(), "memberEdit: ") || !strings.Contains(err.Error(), "decode the captured response") {
				t.Errorf("error = %v, want the decode failure under memberEdit", err)
			}
		})
	}
}

// TestMemberWrites_Texts_NameThePendingAnswer holds the add and the edit to
// naming the answer an approval queue gives.
func TestMemberWrites_Texts_NameThePendingAnswer(t *testing.T) {
	specs := memberSpecsByTool(t, ActionSpecs(nil))
	for _, tool := range []string{"gitlab_project_member_add", "gitlab_project_member_edit"} {
		t.Run(tool, func(t *testing.T) {
			usage, description := specs[tool].Usage, specs[tool].IndividualTool.Description
			if !strings.Contains(usage, WriteStatusPending) || !strings.Contains(description, WriteStatusPending) {
				t.Errorf("usage = %q, description = %q, want both to name %s", usage, description, WriteStatusPending)
			}
		})
	}
}

// TestFormatWriteMarkdown_EachAnswer_SaysWhatHappened verifies the three cards
// a write renders: the member GitLab answered with, the users waiting for an
// administrator, and the members it added without naming them.
func TestFormatWriteMarkdown_EachAnswer_SaysWhatHappened(t *testing.T) {
	member := Output{ID: 10, Username: "alice", AccessLevel: 30}
	pending := WriteOutput{Status: WriteStatusPending, QueuedUsers: map[string]string{"b|ob": queuedMessage, "alice": queuedMessage}}
	added := WriteOutput{Status: WriteStatusSuccess}

	if got, want := FormatWriteMarkdown(WriteOutput{Output: &member}), FormatMarkdown(member); got != want {
		t.Errorf("member card = %q, want %q", got, want)
	}

	got := FormatWriteMarkdown(pending)
	for _, want := range []string{"Waiting for Administrator Approval", "| alice | " + queuedMessage + " |", "| b&#124;ob | ", "Nothing has changed yet for these users", "skipped an unknown username", "Role Promotions", actionMembersList} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("pending card = %q, want it to hold %q", got, want)
			}
		})
	}
	if strings.Contains(got, "ID") {
		t.Errorf("pending card = %q, want no member ID", got)
	}
	if strings.Index(got, "alice") > strings.Index(got, "b&#124;ob") {
		t.Errorf("pending card = %q, want the users in order", got)
	}

	got = FormatWriteMarkdown(added)
	if !strings.Contains(got, "Members Added") || !strings.Contains(got, actionMembersList) || strings.Contains(got, "Role Promotions") {
		t.Errorf("added card = %q, want the members added and the action that lists them", got)
	}
	if !strings.Contains(got, "It skips an unknown username without saying so") {
		t.Errorf("added card = %q, want it to say an unknown username is skipped", got)
	}
	if strings.Contains(got, "ID") {
		t.Errorf("added card = %q, want no member ID", got)
	}
}

// TestWithWriteAnswerSchema_TheSharedSchema_IsLeftAsItWas verifies that the
// rewrite requires the status alone and does not touch the schema reflected
// for the type, which the process shares.
func TestWithWriteAnswerSchema_TheSharedSchema_IsLeftAsItWas(t *testing.T) {
	route := toolutil.RouteAction(nil, Edit)
	before := mustJSON(t, route.OutputSchema)
	spec := WithWriteAnswerSchema(toolutil.NewUpdateActionSpec("x", route, toolutil.ActionSpecOptions{}))
	if required, _ := spec.Route.OutputSchema["required"].([]any); !slices.Equal(required, []any{"status"}) {
		t.Errorf("required = %v, want the status alone", spec.Route.OutputSchema["required"])
	}
	if after := mustJSON(t, route.OutputSchema); after != before {
		t.Errorf("the shared schema changed to %s", after)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %v: %v", value, err)
	}
	return string(data)
}

// TestWriteAnswer_QueuedUsers_AreUltimate verifies that the users waiting for
// an administrator are published to an Ultimate session alone, which is where
// GitLab offers the approval of role promotions.
func TestWriteAnswer_QueuedUsers_AreUltimate(t *testing.T) {
	field, found := reflect.TypeFor[WriteAnswer]().FieldByName("QueuedUsers")
	if !found || field.Tag.Get("tier") != "ultimate" {
		t.Errorf("queued_users tier = %q, want ultimate", field.Tag.Get("tier"))
	}
}

// TestAddInput_Username_SaysWhatSeveralDo verifies that the username text says
// what a call with several does to the members it finds, since the levels,
// dates and roles it leaves out are cleared rather than kept.
func TestAddInput_Username_SaysWhatSeveralDo(t *testing.T) {
	field, _ := reflect.TypeFor[AddInput]().FieldByName("Username")
	if text := field.Tag.Get("jsonschema"); !strings.Contains(text, "overwrites the access level, expiry and custom role of any who already belong") {
		t.Errorf("username = %q, want it to say what is overwritten", text)
	}
}
