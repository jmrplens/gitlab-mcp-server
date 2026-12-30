// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// write_result_test.go holds the add and the edit of a group member to what
// GitLab answers when it does not answer with the member. The reading of those
// answers is members.ReadWriteAnswer's and its own tests hold every form of
// it; these hold the two group handlers to using it.
package groupmembers

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
)

const queuedMessage = "Request queued for administrator approval."

// callWrite runs one write action through its route against an instance that
// answers every request with status and body, and returns the result as the
// JSON object served, held to the output schema the action publishes.
func callWrite(t *testing.T, tool string, params map[string]any, status int, body string) (map[string]any, error) {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, status, body)
	}))
	spec := groupMemberSpecsByTool(t, ActionSpecs(client))[tool]
	args := map[string]any{"group_id": "5", "access_level": 30}
	maps.Copy(args, params)
	result, err := spec.Route.Handler(t.Context(), args)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	var schema jsonschema.Schema
	recode(t, result, &object)
	recode(t, spec.Route.OutputSchema, &schema)
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve the output schema: %v", err)
	}
	if err = resolved.Validate(object); err != nil {
		t.Errorf("the result does not satisfy the published output schema: %v\n%v", err, object)
	}
	return object, nil
}

// recode writes value into target through its JSON.
func recode(t *testing.T, value, target any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err = json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
}

// TestGroupMemberWrites_AnsweredWithoutTheMember_AreNotReportedAsAMember
// verifies that a queued change and a call adding several users publish the
// status and the users waiting, and no member of ID 0.
func TestGroupMemberWrites_AnsweredWithoutTheMember_AreNotReportedAsAMember(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		params map[string]any
		status int
		body   string
		want   string
		queued string
	}{
		{
			name: "one user queued", tool: "gitlab_group_member_add", params: map[string]any{"user_id": 10},
			status: http.StatusAccepted, body: `{"message":{"alice":"` + queuedMessage + `"}}`,
			want: members.WriteStatusPending, queued: "alice",
		},
		{
			name: "an edit queued", tool: "gitlab_group_member_edit", params: map[string]any{"user_id": 10},
			status: http.StatusAccepted, body: `{"message":{"alice":"` + queuedMessage + `"}}`,
			want: members.WriteStatusPending, queued: "alice",
		},
		{
			name: "one of several users queued", tool: "gitlab_group_member_add", params: map[string]any{"username": "alice,bruno"},
			status: http.StatusCreated, body: `{"queued_users":{"bruno":"` + queuedMessage + `"},"status":"success"}`,
			want: members.WriteStatusPending, queued: "bruno",
		},
		{
			name: "several users added", tool: "gitlab_group_member_add", params: map[string]any{"username": "alice,bruno"},
			status: http.StatusCreated, body: `{"status":"success"}`,
			want: members.WriteStatusSuccess,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := callWrite(t, tc.tool, tc.params, tc.status, tc.body)
			if err != nil {
				t.Fatalf("%s error = %v, want GitLab's answer reported", tc.tool, err)
			}
			if got["status"] != tc.want {
				t.Errorf("status = %v, want %s", got["status"], tc.want)
			}
			queued, _ := got["queued_users"].(map[string]any)
			if tc.queued == "" && queued != nil || tc.queued != "" && (len(queued) != 1 || queued[tc.queued] != queuedMessage) {
				t.Errorf("queued_users = %v, want the message for %q alone", got["queued_users"], tc.queued)
			}
			for _, key := range []string{"id", "username", "access_level"} {
				if value, has := got[key]; has {
					t.Errorf("%s = %v, want no member", key, value)
				}
			}
		})
	}
}

// TestGroupMemberWrites_AnsweredWithTheMember_CarryItAndTheStatus verifies
// that a change GitLab applied keeps the member's fields at the top level,
// with the status beside them.
func TestGroupMemberWrites_AnsweredWithTheMember_CarryItAndTheStatus(t *testing.T) {
	for _, tool := range []string{"gitlab_group_member_add", "gitlab_group_member_edit"} {
		t.Run(tool, func(t *testing.T) {
			got, err := callWrite(t, tool, map[string]any{"user_id": 10}, http.StatusOK, `{"id":10,"username":"alice","access_level":30}`)
			if err != nil {
				t.Fatalf("%s error = %v", tool, err)
			}
			if got["status"] != members.WriteStatusSuccess || got["id"] != float64(10) || got["username"] != "alice" {
				t.Errorf("result = %v, want alice and the status %s", got, members.WriteStatusSuccess)
			}
		})
	}
}

// TestAddMember_AUserRefusedAmongSeveral_IsAnError verifies that the 201 whose
// body says error is an error carrying GitLab's reason and the action that
// says who was added.
func TestAddMember_AUserRefusedAmongSeveral_IsAnError(t *testing.T) {
	_, err := callWrite(t, "gitlab_group_member_add", map[string]any{"username": "alice,bruno"}, http.StatusCreated,
		`{"message":"bruno: Access level is not included in the list","status":"error"}`)
	if err == nil {
		t.Fatal("error = nil, want GitLab's refusal of bruno")
	}
	for _, want := range []string{"group_member_add: ", "bruno: Access level is not included in the list", actionGroupMembers} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to hold %q", err, want)
			}
		})
	}
}

// TestGroupMemberWrites_Texts_NameThePendingAnswer verifies that the usage and
// the description of both writes name the status a queued change carries.
func TestGroupMemberWrites_Texts_NameThePendingAnswer(t *testing.T) {
	specs := groupMemberSpecsByTool(t, ActionSpecs(nil))
	for _, tool := range []string{"gitlab_group_member_add", "gitlab_group_member_edit"} {
		t.Run(tool, func(t *testing.T) {
			for name, text := range map[string]string{"usage": specs[tool].Usage, "description": specs[tool].IndividualTool.Description} {
				if !strings.Contains(text, members.WriteStatusPending) {
					t.Errorf("%s = %q, want it to name %s", name, text, members.WriteStatusPending)
				}
			}
		})
	}
}

// TestFormatMemberWriteMarkdown_WithAndWithoutTheMember verifies that a write
// renders the member's card when GitLab answered with one, and the users
// waiting with the group's own list action when it did not.
func TestFormatMemberWriteMarkdown_WithAndWithoutTheMember(t *testing.T) {
	member := Output{ID: 10, Username: "alice", AccessLevel: 30}
	if got, want := FormatMemberWriteMarkdown(WriteOutput{Output: &member}), FormatMemberMarkdown(member); got != want {
		t.Errorf("member card = %q, want %q", got, want)
	}
	pending := WriteOutput{Status: members.WriteStatusPending, QueuedUsers: map[string]string{"alice": queuedMessage}}
	got := FormatMemberWriteMarkdown(pending)
	if !strings.Contains(got, "| alice | "+queuedMessage+" |") || !strings.Contains(got, "'"+actionGroupMembers+"'") {
		t.Errorf("pending card = %q, want alice waiting and %s", got, actionGroupMembers)
	}
}

// TestAddMember_ANullAnswer_IsAnError verifies that a body of null, which the
// SDK decodes into no member at all, is an error rather than a panic.
func TestAddMember_ANullAnswer_IsAnError(t *testing.T) {
	_, err := callWrite(t, "gitlab_group_member_add", map[string]any{"user_id": 10}, http.StatusCreated, `null`)
	if err == nil || !strings.Contains(err.Error(), "without the member") || !strings.Contains(err.Error(), actionGroupMembers) {
		t.Errorf("error = %v, want it to say GitLab answered without the member and name %s", err, actionGroupMembers)
	}
}

// TestAddMemberInput_Username_SaysWhatSeveralDo verifies that the username
// text says what a call with several does to the members it finds, as the
// project's does.
func TestAddMemberInput_Username_SaysWhatSeveralDo(t *testing.T) {
	field, _ := reflect.TypeFor[AddInput]().FieldByName("Username")
	if text := field.Tag.Get("jsonschema"); !strings.Contains(text, "overwrites the access level, expiry and custom role of any who already belong") {
		t.Errorf("username = %q, want it to say what is overwritten", text)
	}
}
