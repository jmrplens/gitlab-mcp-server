// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protection_check_test.go holds what the protect and the update of a group's
// protected branch answer when GitLab stored less than was asked, and when the
// rule was already there.
package groupprotectedbranches

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// groupRuleJSON is a group's protected branch every Maintainer pushes to and
// merges into.
const groupRuleJSON = `{"id":1,"name":"main","push_access_levels":[{"id":10,"access_level":40,"access_level_description":"Maintainers"}],` +
	`"merge_access_levels":[{"id":20,"access_level":40,"access_level_description":"Maintainers"}],"unprotect_access_levels":[],"allow_force_push":false}`

// ruleAnswering is a stand-in GitLab that answers a write with status and body,
// and a read of the rule with groupRuleJSON.
func ruleAnswering(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			testutil.RespondJSON(w, http.StatusOK, groupRuleJSON)
			return
		}
		testutil.RespondJSON(w, status, body)
	})
}

// assertAnswer holds the rendered answer to whether it is an error and to what
// it says and does not say.
func assertAnswer(t *testing.T, out Output, isError bool, says, silent []string) {
	t.Helper()
	result := toolutil.MarkdownForResult(out)
	if result == nil || len(result.Content) != 1 {
		t.Fatalf("the answer renders as %+v, want one block", result)
	}
	block, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("the block is a %T, want text", result.Content[0])
	}
	if result.IsError != isError {
		t.Errorf("the answer is marked as an error = %t, want %t", result.IsError, isError)
	}
	for _, want := range says {
		if !strings.Contains(block.Text, want) {
			t.Errorf("the answer does not say %q:\n%s", want, block.Text)
		}
	}
	for _, unwanted := range silent {
		if strings.Contains(block.Text, unwanted) {
			t.Errorf("the answer says %q:\n%s", unwanted, block.Text)
		}
	}
}

// TestProtect_TheAnswerSaysWhatGitLabStored verifies what the protect answers
// for a rule that holds all that was asked, for one GitLab dropped a part of,
// and for one that was already there, which it reads and does not change.
func TestProtect_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	const conflict = `{"message":"409 Conflict: Protected branch 'main' already exists"}`
	cases := []struct {
		name    string
		gitlab  http.Handler
		input   ProtectInput
		isError bool
		says    []string
		silent  []string
	}{
		{
			name: "all that was asked is there", gitlab: ruleAnswering(http.StatusCreated, groupRuleJSON),
			input:  ProtectInput{PushAccessLevel: new(40), AllowForcePush: new(false)},
			silent: []string{"Already protected", "Not there"},
		},
		{
			name: "code owner approval that was not taken", gitlab: ruleAnswering(http.StatusCreated, groupRuleJSON),
			input: ProtectInput{CodeOwnerApprovalRequired: new(true)}, isError: true,
			says:   []string{"The rule was created without a part", "do not repeat", "code_owner_approval_required true (GitLab answers false)", actionGet},
			silent: []string{actionUnprotect},
		},
		{
			name: "a merge role that was not taken", gitlab: ruleAnswering(http.StatusCreated, groupRuleJSON),
			input: ProtectInput{PushAccessLevel: new(40), MergeAccessLevel: new(30)}, isError: true,
			says:   []string{"**Not there**: merge_access_level Developer\n"},
			silent: []string{actionUnprotect, "push_access_level Maintainer"},
		},
		{
			name: "already protected as asked", gitlab: ruleAnswering(http.StatusConflict, conflict),
			input: ProtectInput{MergeAccessLevel: new(40)},
			says:  []string{"Already protected", "nothing was changed"},
		},
		{
			name: "already protected with other roles", gitlab: ruleAnswering(http.StatusConflict, conflict),
			input:   ProtectInput{PushAccessLevel: new(0), AllowedToMerge: []NewBranchPermissionInput{{MemberRoleID: new(int64(42))}}},
			isError: true,
			says:    []string{"nothing was changed", "push_access_level No access", "allowed_to_merge custom role 42", actionUpdate},
			silent:  []string{actionUnprotect},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.GroupID, tc.input.Name = "mygroup", "main"
			out, err := Protect(t.Context(), testutil.NewTestClient(t, tc.gitlab), tc.input)
			if err != nil {
				t.Fatalf("Protect() error = %v", err)
			}
			if out.ID != 1 {
				t.Errorf("the output is %+v, want the rule GitLab holds", out)
			}
			assertAnswer(t, out, tc.isError, tc.says, tc.silent)
		})
	}
}

// TestProtect_TheExistingRuleCannotBeRead verifies the two ways the rule a 409
// names is not told: a refusal of the read keeps GitLab's refusal of the write,
// and an answer that is not a rule is an error of its own.
func TestProtect_TheExistingRuleCannotBeRead(t *testing.T) {
	cases := []struct {
		name, body string
		status     int
		says       []string
	}{
		{"the read is refused", `{"message":"403 Forbidden"}`, http.StatusForbidden, []string{"409", "nothing was changed", actionList}},
		{"the access levels are not a list of objects", `{"id":1,"name":"main","push_access_levels":[{"member_role_name":7}]}`, http.StatusOK, []string{"protectGroupBranch"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					testutil.RespondJSON(w, tc.status, tc.body)
					return
				}
				testutil.RespondJSON(w, http.StatusConflict, `{"message":"409 Conflict"}`)
			}))
			_, err := Protect(t.Context(), client, ProtectInput{GroupID: "mygroup", Name: "main"})
			for _, want := range tc.says {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			}
		})
	}
}

// TestUpdate_TheAnswerSaysWhatGitLabStored verifies the same of the update: an
// entry that is not there, one that was not removed and an unprotect level
// GitLab did not take are told as parts of an update, and an update it took
// whole is the rule alone.
func TestUpdate_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	cases := []struct {
		name  string
		input UpdateInput
		says  []string
	}{
		{name: "nothing was named"},
		{name: "a role that is there", input: UpdateInput{AllowedToPush: []BranchPermissionInput{{AccessLevel: new(40)}}}},
		{name: "a role that is not there", input: UpdateInput{AllowedToPush: []BranchPermissionInput{{AccessLevel: new(30)}}}, says: []string{"allowed_to_push Developer"}},
		{name: "an entry that was not removed", input: UpdateInput{AllowedToMerge: []BranchPermissionInput{{ID: new(int64(20)), Destroy: new(true)}}}, says: []string{"allowed_to_merge entry 20 removed (it is still there)"}},
		{name: "an entry that is kept and is there", input: UpdateInput{AllowedToMerge: []BranchPermissionInput{{ID: new(int64(20)), AccessLevel: new(40), Destroy: new(false)}}}},
		{name: "an unprotect level that was not taken", input: UpdateInput{UnprotectAccessLevel: new(40)}, says: []string{"unprotect_access_level Maintainer"}},
		{name: "nobody may unprotect, and GitLab answers no entry for it", input: UpdateInput{UnprotectAccessLevel: new(0)}, says: []string{"unprotect_access_level No access"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.GroupID, tc.input.Branch = "mygroup", "main"
			out, err := Update(t.Context(), testutil.NewTestClient(t, ruleAnswering(http.StatusOK, groupRuleJSON)), tc.input)
			if err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			if len(tc.says) == 0 {
				assertAnswer(t, out, false, []string{actionUnprotect}, []string{"Not there"})
				return
			}
			assertAnswer(t, out, true, append([]string{"GitLab answered this update without applying a part of it", "do not repeat", actionGet}, tc.says...), []string{actionUnprotect, "was created"})
		})
	}
}

// TestUpdate_AnEntryTheRuleHas verifies that GitLab's refusal of a role the
// rule already has is explained, since an update adds.
func TestUpdate_AnEntryTheRuleHas(t *testing.T) {
	client := testutil.NewTestClient(t, ruleAnswering(http.StatusUnprocessableEntity, `{"message":["Push access levels access level has already been taken"]}`))
	_, err := Update(t.Context(), client, UpdateInput{GroupID: "mygroup", Branch: "main", AllowedToPush: []BranchPermissionInput{{AccessLevel: new(40)}}})
	for _, want := range []string{"has already been taken", "nothing was changed", actionGet} {
		t.Run(want, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to say %q", err, want)
			}
		})
	}
}

// TestProtectInput_TheFieldsOfAStoredEntry_AreExplained verifies that an entry
// of a new rule that gives an id or asks to be removed is refused before GitLab
// answers it with a bare 404, naming the action that takes both.
func TestProtectInput_TheFieldsOfAStoredEntry_AreExplained(t *testing.T) {
	for _, field := range []string{"id", "_destroy"} {
		t.Run(field, func(t *testing.T) {
			_, err := toolutil.UnmarshalParams[ProtectInput](map[string]any{
				"group_id": "mygroup", "name": "main", "allowed_to_push": []any{map[string]any{field: 7}},
			})
			for _, want := range []string{"a new rule has none", actionUpdate} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			}
		})
	}
}

// TestUpdate_NotFound_NamesTheEntryAsTheOtherReason verifies that the 404 of an
// update that gives an entry's id says the entry may be what is missing, and
// that one of an update that gives none blames the rule alone.
func TestUpdate_NotFound_NamesTheEntryAsTheOtherReason(t *testing.T) {
	const entryReason = "no entry with an id the call gives"
	for _, tc := range []struct {
		name  string
		entry BranchPermissionInput
		want  bool
	}{
		{"an entry named by its id", BranchPermissionInput{ID: new(int64(99999)), AccessLevel: new(30)}, true},
		{"no entry named", BranchPermissionInput{AccessLevel: new(30)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, ruleAnswering(http.StatusNotFound, `{"message":"404 Not found"}`))
			_, err := Update(t.Context(), client, UpdateInput{GroupID: "mygroup", Branch: "main", AllowedToMerge: []BranchPermissionInput{tc.entry}})
			if err == nil || strings.Contains(err.Error(), entryReason) != tc.want {
				t.Errorf("error = %v, want it to name the entry = %t", err, tc.want)
			}
		})
	}
}

// TestUpdate_ARemovalWithoutID_IsRefused verifies that an update is not sent
// with an entry to remove that names none, which GitLab ignores.
func TestUpdate_ARemovalWithoutID_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a request was sent")
		testutil.RespondJSON(w, http.StatusOK, groupRuleJSON)
	}))
	removal := []BranchPermissionInput{{AccessLevel: new(40), Destroy: new(true)}}
	_, err := Update(t.Context(), client, UpdateInput{GroupID: "mygroup", Branch: "main", AllowedToUnprotect: removal})
	if err == nil || !strings.Contains(err.Error(), "allowed_to_unprotect with _destroy needs the id") {
		t.Errorf("error = %v, want it to ask for the id", err)
	}
}
