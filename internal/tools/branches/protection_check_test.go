// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protection_check_test.go holds what branch.protect and
// branch.update_protected answer when GitLab stored less than was asked, and
// when the rule was already there.
package branches

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The versions a Community Edition and an Enterprise Edition instance report.
const (
	communityVersion    = `{"version":"19.7.0","enterprise":false}`
	oldCommunityVersion = `{"version":"18.10.8","enterprise":false}`
	enterpriseVersion   = `{"version":"19.7.0-ee","enterprise":true}`
)

// ruleGitLab is a stand-in GitLab with one protected branch rule on main: it
// answers the version, a write of the rule with writeStatus and rule, and a
// read of it with rule.
type ruleGitLab struct {
	version     string
	writeStatus int
	rule        string
}

// client returns a client of the stand-in that has read its version when it
// has one, and the requests it was sent besides that read.
func (g ruleGitLab) client(t *testing.T) (*gitlabclient.Client, *testutil.VersionedGitLab) {
	t.Helper()
	gitlab := &testutil.VersionedGitLab{VersionStatus: http.StatusOK, VersionBody: g.version, Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || g.writeStatus < http.StatusBadRequest {
			status := g.writeStatus
			if r.Method == http.MethodGet {
				status = http.StatusOK
			}
			testutil.RespondJSON(w, status, g.rule)
			return
		}
		testutil.RespondJSON(w, g.writeStatus, `{"message":"Protected branch 'main' already exists"}`)
	})}
	client := testutil.NewTestClient(t, gitlab)
	if g.version != "" {
		if _, answered := client.ReadVersion(t.Context()); !answered {
			t.Fatal("the stand-in did not answer its version")
		}
	}
	return client, gitlab
}

// rendered returns the text of an answer as its formatter writes it and
// whether the answer is marked as an error.
func rendered(t *testing.T, out ProtectedOutput) (string, bool) {
	t.Helper()
	result := toolutil.MarkdownForResult(out)
	if result == nil || len(result.Content) != 1 {
		t.Fatalf("the answer renders as %+v, want one block", result)
	}
	block, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("the block is a %T, want text", result.Content[0])
	}
	return block.Text, result.IsError
}

// TestProtect_TheAnswerSaysWhatGitLabStored verifies what branch.protect
// answers for each way GitLab takes the call: the rule alone when it holds all
// that was asked, an answer marked as an error, with the rule in full, when
// GitLab dropped a part, and for a rule that was already there the same
// comparison, saying that nothing was changed.
func TestProtect_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	const maintainers = `{"id":10,"access_level":40,"access_level_description":"Maintainers"}`
	rule := func(push string) string {
		return `{"id":1,"name":"main","push_access_levels":[` + push + `],"merge_access_levels":[` + maintainers + `],"allow_force_push":false}`
	}
	cases := []struct {
		name    string
		gitlab  ruleGitLab
		input   ProtectInput
		isError bool
		says    []string
		silent  []string
	}{
		{
			name:   "all that was asked is there",
			gitlab: ruleGitLab{writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:  ProtectInput{PushAccessLevel: new(40)},
			silent: []string{"Already protected", "Not there", "Not confirmed"},
		},
		{
			name:    "a user Community Edition dropped",
			gitlab:  ruleGitLab{version: communityVersion, writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:   ProtectInput{AllowedToPush: []BranchPermissionInput{{UserID: new(int64(5))}}},
			isError: true,
			says:    []string{"do not repeat", "allowed_to_push user 5", "Community Edition", "Maintainer", "branch.get_protected"},
			silent:  []string{"branch.unprotect"},
		},
		{
			name:    "code owner approval a project's plan does not have",
			gitlab:  ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:   ProtectInput{CodeOwnerApprovalRequired: new(true)},
			isError: true,
			says:    []string{"code_owner_approval_required true (GitLab answers false)", "Premium or Ultimate"},
			silent:  []string{"Community Edition"},
		},
		{
			name:    "force push GitLab answers false",
			gitlab:  ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:   ProtectInput{AllowForcePush: new(true)},
			isError: true,
			says:    []string{"allow_force_push true (GitLab answers false)", "security policy"},
		},
		{
			name:   "already protected as asked",
			gitlab: ruleGitLab{writeStatus: http.StatusConflict, rule: rule(maintainers)},
			input:  ProtectInput{PushAccessLevel: new(40), MergeAccessLevel: new(40), AllowForcePush: new(false)},
			says:   []string{"Already protected", "nothing was changed"},
			silent: []string{"Not there", "Also in the rule"},
		},
		{
			name:    "already protected with other roles",
			gitlab:  ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusConflict, rule: rule(maintainers)},
			input:   ProtectInput{PushAccessLevel: new(0)},
			isError: true,
			says:    []string{"Already protected", "nothing was changed", "push_access_level No access", "branch.update_protected"},
			silent:  []string{"branch.unprotect"},
		},
		{
			name:    "already protected with other roles on Community Edition",
			gitlab:  ruleGitLab{version: communityVersion, writeStatus: http.StatusConflict, rule: rule(maintainers)},
			input:   ProtectInput{PushAccessLevel: new(30)},
			isError: true,
			says:    []string{"nothing was changed", "push_access_level Developer", "branch.legacy_protect"},
			silent:  []string{"branch.unprotect"},
		},
		{
			name:    "already protected without force push on Community Edition",
			gitlab:  ruleGitLab{version: communityVersion, writeStatus: http.StatusConflict, rule: rule(maintainers)},
			input:   ProtectInput{PushAccessLevel: new(40), AllowForcePush: new(true)},
			isError: true,
			says:    []string{"nothing was changed", "allow_force_push true (GitLab answers false)", "branch.update_protected"},
			silent:  []string{"branch.legacy_protect", "branch.unprotect"},
		},
		{
			name: "already protected with one more role than asked",
			gitlab: ruleGitLab{writeStatus: http.StatusConflict, rule: rule(maintainers +
				`,{"id":11,"access_level":30,"access_level_description":"Developers + Maintainers"}`)},
			input: ProtectInput{PushAccessLevel: new(40)},
			says:  []string{"Already protected", "Also in the rule", "allowed_to_push Developer"},
		},
		{
			name: "a group the token cannot read",
			gitlab: ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusCreated, rule: rule(
				`{"id":12,"access_level":40,"access_level_description":"Group","user_id":null,"group_id":null}`,
			)},
			input: ProtectInput{AllowedToPush: []BranchPermissionInput{{GroupID: new(int64(9))}}},
			says:  []string{"Not confirmed", "allowed_to_push group 9", "branch.get_protected"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := tc.gitlab.client(t)
			tc.input.ProjectID, tc.input.BranchName = "42", "main"
			out, err := Protect(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtProtectErr, err)
			}
			if out.ID != 1 || len(out.PushAccessLevels) == 0 {
				t.Errorf("the output is %+v, want the rule GitLab holds", out)
			}
			assertAnswer(t, out, tc.isError, tc.says, tc.silent)
		})
	}
}

// assertAnswer holds the rendered answer to whether it is an error and to what
// it says and does not say.
func assertAnswer(t *testing.T, out ProtectedOutput, isError bool, says, silent []string) {
	t.Helper()
	text, marked := rendered(t, out)
	if marked != isError {
		t.Errorf("the answer is marked as an error = %t, want %t", marked, isError)
	}
	for _, want := range says {
		if !strings.Contains(text, want) {
			t.Errorf("the answer does not say %q:\n%s", want, text)
		}
	}
	for _, unwanted := range silent {
		if strings.Contains(text, unwanted) {
			t.Errorf("the answer says %q:\n%s", unwanted, text)
		}
	}
}

// TestProtectedUpdate_TheAnswerSaysWhatGitLabStored verifies the same of
// branch.update_protected: an entry GitLab dropped, one it left in place, a new
// value it did not take and a name it did not change are told, and an update
// it took whole is the rule alone.
func TestProtectedUpdate_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	const rule = `{"id":1,"name":"main","push_access_levels":[{"id":10,"access_level":40,"access_level_description":"Maintainers"}],"merge_access_levels":[]}`
	cases := []struct {
		name    string
		input   ProtectedUpdateInput
		isError bool
		says    []string
	}{
		{name: "nothing was named", input: ProtectedUpdateInput{}},
		{name: "the entry holds what was asked", input: ProtectedUpdateInput{Name: "main", AllowedToPush: []BranchPermissionInput{{ID: new(int64(10)), AccessLevel: new(40)}}}},
		{name: "an entry that was asked to stay", input: ProtectedUpdateInput{AllowedToPush: []BranchPermissionInput{{ID: new(int64(10)), Destroy: new(false)}}}},
		{
			name: "a user that was dropped", isError: true,
			input: ProtectedUpdateInput{AllowedToPush: []BranchPermissionInput{{UserID: new(int64(5))}}},
			says:  []string{"do not repeat", "allowed_to_push user 5", "branch.get_protected"},
		},
		{
			name: "an entry that was not removed", isError: true,
			input: ProtectedUpdateInput{AllowedToPush: []BranchPermissionInput{{ID: new(int64(10)), Destroy: new(true)}}},
			says:  []string{"allowed_to_push entry 10 removed (it is still there)"},
		},
		{
			name: "a level that was not changed", isError: true,
			input: ProtectedUpdateInput{AllowedToPush: []BranchPermissionInput{{ID: new(int64(10)), AccessLevel: new(30)}}},
			says:  []string{"allowed_to_push entry 10 as Developer"},
		},
		{
			name: "a name that was not changed", isError: true,
			input: ProtectedUpdateInput{Name: "release/*"},
			says:  []string{"name release/"},
		},
		{
			name: "an unprotect level that was dropped", isError: true,
			input: ProtectedUpdateInput{UnprotectAccessLevel: 40},
			says:  []string{"unprotect_access_level Maintainer"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := ruleGitLab{version: communityVersion, writeStatus: http.StatusOK, rule: rule}.client(t)
			tc.input.ProjectID, tc.input.BranchName = "42", "main"
			out, err := ProtectedUpdate(context.Background(), client, tc.input)
			if err != nil {
				t.Fatalf("ProtectedUpdate() unexpected error: %v", err)
			}
			silent := []string{"Not there"}
			if tc.isError {
				silent = []string{actionBranchUnprotect}
			}
			assertAnswer(t, out, tc.isError, tc.says, silent)
		})
	}
}

// TestProtectedUpdate_AnEntryTheRuleHas verifies that GitLab's refusal of an
// entry the rule already has is explained: an update adds, so asking for a role
// that is there changes nothing, and any other 422 carries GitLab's words
// alone.
func TestProtectedUpdate_AnEntryTheRuleHas(t *testing.T) {
	cases := []struct {
		name, message string
		explained     bool
	}{
		{"a role that is there", "Push access levels access level has already been taken", true},
		{"a name another rule has", "Name has already been taken", false},
		{"another refusal", "Push access levels user is not a member of the project", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusUnprocessableEntity, `{"message":["`+tc.message+`"]}`)
			}))
			_, err := ProtectedUpdate(t.Context(), client, ProtectedUpdateInput{
				ProjectID: "42", BranchName: "main", AllowedToPush: []BranchPermissionInput{{AccessLevel: new(40)}},
			})
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("error = %v, want GitLab's message", err)
			}
			if got := strings.Contains(err.Error(), "an update adds the entries it is given"); got != tc.explained {
				t.Errorf("the refusal is explained = %t, want %t: %v", got, tc.explained, err)
			}
		})
	}
}

// TestProtectedBranchWrites_RefuseWhatGitLabWouldDrop verifies that neither
// write is sent when what it asks for is known to be dropped: the removal of an
// entry nobody named, which GitLab ignores, and any entry of allowed_to_push
// on a Community Edition release that does not read them.
func TestProtectedBranchWrites_RefuseWhatGitLabWouldDrop(t *testing.T) {
	key := []BranchPermissionInput{{DeployKeyID: new(int64(3))}}
	cases := []struct {
		name    string
		version string
		entries []BranchPermissionInput
		says    []string
	}{
		{"a removal without the entry's id", enterpriseVersion, []BranchPermissionInput{{AccessLevel: new(40), Destroy: new(true)}}, []string{"allowed_to_push", "_destroy", "id"}},
		{"a deploy key on an older Community Edition", oldCommunityVersion, key, []string{"allowed_to_push", "18.11", "18.10.8", "nothing was sent"}},
		{"a deploy key on Community Edition", communityVersion, key, nil},
		{"a deploy key on an Enterprise Edition", `{"version":"18.0.0-ee","enterprise":true}`, key, nil},
		{"a deploy key on an instance of unknown build", "", key, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, gitlab := ruleGitLab{version: tc.version, writeStatus: http.StatusCreated, rule: `{"id":1,"name":"main","push_access_levels":[{"id":10,"access_level":40,"access_level_description":"ci","deploy_key_id":3}]}`}.client(t)
			_, protectErr := Protect(t.Context(), client, ProtectInput{ProjectID: "42", BranchName: "main", AllowedToPush: tc.entries})
			_, updateErr := ProtectedUpdate(t.Context(), client, ProtectedUpdateInput{ProjectID: "42", BranchName: "main", AllowedToPush: tc.entries})
			if len(tc.says) == 0 {
				if protectErr != nil || updateErr != nil || gitlab.Sent() != 2 {
					t.Errorf("errors = %v and %v after %d write(s), want both sent", protectErr, updateErr, gitlab.Sent())
				}
				return
			}
			if gitlab.Sent() != 0 {
				t.Errorf("%d request(s) were sent, want none", gitlab.Sent())
			}
			for _, err := range []error{protectErr, updateErr} {
				for _, want := range tc.says {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("error = %v, want it to say %q", err, want)
					}
				}
			}
		})
	}
}
