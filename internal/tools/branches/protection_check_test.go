// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protection_check_test.go holds what branch.protect and
// branch.update_protected answer when GitLab stored less than was asked, and
// when the rule was already there.
package branches

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The versions a Community Edition and an Enterprise Edition instance report.
const (
	communityVersion    = `{"version":"19.7.0","enterprise":false}`
	oldCommunityVersion = `{"version":"18.10.8","enterprise":false}`
	enterpriseVersion   = `{"version":"19.7.0-ee","enterprise":true}`

	// lastWithoutEntryIDs is the last release whose Community Edition drops the
	// id and _destroy of an entry.
	lastWithoutEntryIDs = `{"version":"19.6.2","enterprise":false}`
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
			input:   ProtectInput{AllowedToPush: []NewBranchPermissionInput{{UserID: new(int64(5))}}},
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
			// A rule with no unprotect entry leaves that to every Maintainer, so
			// it does not hold the No access asked for.
			name:    "nobody may unprotect, and GitLab answers no entry for it",
			gitlab:  ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:   ProtectInput{AllowedToUnprotect: []NewBranchRolePermissionInput{{AccessLevel: new(0)}}},
			isError: true,
			says:    []string{"allowed_to_unprotect No access"},
		},
		{
			// Community Edition takes allow_force_push, so the edition is not
			// why it is false.
			name:    "force push Community Edition answers false",
			gitlab:  ruleGitLab{version: communityVersion, writeStatus: http.StatusCreated, rule: rule(maintainers)},
			input:   ProtectInput{AllowForcePush: new(true)},
			isError: true,
			says:    []string{"allow_force_push true (GitLab answers false)", "security policy"},
			silent:  []string{"This GitLab is Community Edition"},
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
			silent:  []string{"branch.legacy_protect", "branch.unprotect", "**Why**"},
		},
		{
			// GitLab dropped nothing here: the rule never held the key, which
			// this instance takes.
			name:    "already protected without the deploy key on Community Edition",
			gitlab:  ruleGitLab{version: communityVersion, writeStatus: http.StatusConflict, rule: rule(maintainers)},
			input:   ProtectInput{AllowedToPush: []NewBranchPermissionInput{{DeployKeyID: new(int64(3))}}},
			isError: true,
			says:    []string{"nothing was changed", "allowed_to_push deploy key 3", "branch.update_protected"},
			silent:  []string{"**Why**", "Community Edition", "branch.unprotect"},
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
			input: ProtectInput{AllowedToPush: []NewBranchPermissionInput{{GroupID: new(int64(9))}}},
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

// TestProtect_EachListIsJudgedByItsOwnParams verifies that who may push, merge
// and unprotect are each compared with what the call asked of that list, by the
// level and by the entries: a part GitLab dropped is named by its own param,
// and one it stored is not reported, whatever the other lists hold.
func TestProtect_EachListIsJudgedByItsOwnParams(t *testing.T) {
	const rule = `{"id":1,"name":"main",` +
		`"push_access_levels":[{"id":10,"access_level":0,"access_level_description":"No one"}],` +
		`"merge_access_levels":[{"id":20,"access_level":40,"access_level_description":"Maintainers"},{"id":21,"access_level":40,"access_level_description":"Release role","member_role_id":8}],` +
		`"unprotect_access_levels":[{"id":30,"access_level":60,"access_level_description":"Instance admins"}]}`
	role := func(level int) []NewBranchRolePermissionInput {
		return []NewBranchRolePermissionInput{{AccessLevel: &level}}
	}
	customRole := func(id int64) []NewBranchRolePermissionInput {
		return []NewBranchRolePermissionInput{{MemberRoleID: &id}}
	}
	cases := []struct {
		name    string
		input   ProtectInput
		missing string
	}{
		{"every level is stored", ProtectInput{PushAccessLevel: new(0), MergeAccessLevel: new(40), UnprotectAccessLevel: 60}, ""},
		{"a merge level that was dropped", ProtectInput{PushAccessLevel: new(0), MergeAccessLevel: new(0)}, "merge_access_level No access"},
		{"an unprotect level that was dropped", ProtectInput{UnprotectAccessLevel: 40}, "unprotect_access_level Maintainer"},
		{"a merge role that is stored", ProtectInput{AllowedToMerge: role(40)}, ""},
		{"a merge role that was dropped", ProtectInput{AllowedToMerge: role(30)}, "allowed_to_merge Developer"},
		{"a custom role that is stored", ProtectInput{AllowedToMerge: customRole(8)}, ""},
		{"a custom role that was dropped", ProtectInput{AllowedToMerge: customRole(9)}, "allowed_to_merge custom role 9"},
		{"an unprotect role that is stored", ProtectInput{AllowedToUnprotect: role(60)}, ""},
		{"an unprotect role that was dropped", ProtectInput{AllowedToUnprotect: role(30)}, "allowed_to_unprotect Developer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := ruleGitLab{version: enterpriseVersion, writeStatus: http.StatusCreated, rule: rule}.client(t)
			tc.input.ProjectID, tc.input.BranchName = "42", "main"
			out, err := Protect(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtProtectErr, err)
			}
			if tc.missing == "" {
				assertAnswer(t, out, false, nil, []string{"Not there", "Not confirmed"})
				return
			}
			assertAnswer(t, out, true, []string{"**Not there**: " + tc.missing + "\n", "The rule was created without a part"}, nil)
		})
	}
}

// TestProtect_ARuleThatIsThere_TheNextStepCanDoWhatWasAsked verifies the one
// next step of a rule that was there and does not hold what was asked. Where
// the update takes roles it is the update, and so it is elsewhere for a branch
// nobody may push to, by removing the push entries that let somebody. Elsewhere
// the branches API sets Developer or Maintainer on a branch by its exact name, and removes the deploy
// keys, which the step says; for any other level and for a wildcard nothing
// here changes the rule, and the step asks the user instead of naming an action
// that would keep the branch open or open it further.
func TestProtect_ARuleThatIsThere_TheNextStepCanDoWhatWasAsked(t *testing.T) {
	const (
		legacy = "branch.legacy_protect"
		update = "branch.update_protected"
		remove = "_destroy"
		askNow = "Ask the user how to go on"
		// A level no case is told of, so that every other one asked for is
		// missing.
		noneAskedFor = `"push_access_levels":[{"id":10,"access_level":10}],"merge_access_levels":[{"id":20,"access_level":10}]`
	)
	everyStep := []string{legacy, update, remove, askNow, actionBranchUnprotect}
	cases := []struct {
		name    string
		version string
		tier    edition.Tier
		branch  string
		input   ProtectInput
		says    []string
	}{
		{"Developers push on Community Edition", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(30)}, []string{legacy, "deploy key"}},
		{"Maintainers push on Community Edition", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(40)}, []string{legacy}},
		{"Developers merge on Community Edition", communityVersion, edition.Free, "main", ProtectInput{MergeAccessLevel: new(30)}, []string{legacy}},
		{"nobody pushes on Community Edition", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(0)}, []string{update, remove, `allowed_to_push [{"id": 10, "_destroy": true}]`, "A rule with no push entry left lets nobody push"}},
		{"nobody pushes on a wildcard of Community Edition", communityVersion, edition.Free, "release/*", ProtectInput{PushAccessLevel: new(0)}, []string{update, remove}},
		{"nobody pushes before an entry had an id", lastWithoutEntryIDs, edition.Free, "main", ProtectInput{PushAccessLevel: new(0)}, []string{askNow, "repository settings"}},
		{"nobody pushes or merges on Community Edition", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(0), MergeAccessLevel: new(0)}, []string{update, remove, "Who may merge stays as it is, so ask the user"}},
		{"administrators push on Community Edition", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(60)}, []string{askNow}},
		{"nobody merges on Community Edition", communityVersion, edition.Free, "main", ProtectInput{MergeAccessLevel: new(0)}, []string{askNow}},
		{"one level of two it cannot set", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(30), MergeAccessLevel: new(0)}, []string{askNow}},
		{"a level it cannot set that the rule holds", communityVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(30), MergeAccessLevel: new(10)}, []string{legacy}},
		{"a wildcard on Community Edition", communityVersion, edition.Free, "release/*", ProtectInput{PushAccessLevel: new(30)}, []string{askNow}},
		{"force push alone on Community Edition", communityVersion, edition.Free, "release/*", ProtectInput{AllowForcePush: new(true)}, []string{update, remove}},
		{"force push alone before an entry had an id", lastWithoutEntryIDs, edition.Free, "main", ProtectInput{AllowForcePush: new(true)}, []string{update}},
		{"Developers push on a build nobody read", "", edition.Free, "main", ProtectInput{PushAccessLevel: new(30)}, []string{legacy, "deploy key"}},
		{"nobody pushes on a build nobody read", "", edition.Free, "main", ProtectInput{PushAccessLevel: new(0)}, []string{update, remove}},
		{"a paid tier pinned on a build nobody read", "", edition.Premium, "main", ProtectInput{PushAccessLevel: new(30)}, []string{update, remove}},
		{"a paid tier pinned on Community Edition", communityVersion, edition.Premium, "main", ProtectInput{PushAccessLevel: new(30)}, []string{legacy}},
		{"nobody pushes on Enterprise Edition", enterpriseVersion, edition.Free, "main", ProtectInput{PushAccessLevel: new(0)}, []string{update, remove}},
		{"a wildcard on Enterprise Edition", enterpriseVersion, edition.Free, "release/*", ProtectInput{PushAccessLevel: new(30)}, []string{update, remove}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := ruleGitLab{version: tc.version, writeStatus: http.StatusConflict, rule: `{"id":1,"name":"` + tc.branch + `",` + noneAskedFor + `}`}.client(t)
			if tc.tier != edition.Free {
				client.PinTier(tc.tier)
			}
			tc.input.ProjectID, tc.input.BranchName = "42", tc.branch
			out, err := Protect(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf(fmtProtectErr, err)
			}
			unsaid := slices.DeleteFunc(slices.Clone(everyStep), func(step string) bool { return slices.Contains(tc.says, step) })
			assertAnswer(t, out, true, tc.says, unsaid)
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
// branch.update_protected: an entry GitLab dropped, one it left in place and a
// new value it did not take are told as parts of an update, and an update it
// took whole is the rule alone.
func TestProtectedUpdate_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	const rule = `{"id":1,"name":"main","push_access_levels":[{"id":10,"access_level":40,"access_level_description":"Maintainers"}],"merge_access_levels":[]}`
	cases := []struct {
		name    string
		input   ProtectedUpdateInput
		isError bool
		says    []string
	}{
		{name: "nothing was named", input: ProtectedUpdateInput{}},
		{name: "the entry holds what was asked", input: ProtectedUpdateInput{AllowedToPush: []BranchPermissionInput{{ID: new(int64(10)), AccessLevel: new(40)}}}},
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
			if !tc.isError {
				assertAnswer(t, out, false, nil, []string{"Not there"})
				return
			}
			assertAnswer(t, out, true, append(tc.says, "GitLab answered this update without applying a part of it"), []string{actionBranchUnprotect, "was created"})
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
// entry nobody named, which GitLab ignores, any entry of allowed_to_push on a
// Community Edition release that does not read them, and an entry named by its
// id on one that reads no id.
func TestProtectedBranchWrites_RefuseWhatGitLabWouldDrop(t *testing.T) {
	newKey := []NewBranchPermissionInput{{DeployKeyID: new(int64(3))}}
	key := []BranchPermissionInput{{DeployKeyID: new(int64(3))}}
	named := []BranchPermissionInput{{ID: new(int64(10)), DeployKeyID: new(int64(3))}}
	cases := []struct {
		name    string
		version string
		// protect is nil for an entry only an update takes.
		protect []NewBranchPermissionInput
		update  []BranchPermissionInput
		says    []string
	}{
		{"an entry named by its id before Community Edition reads one", lastWithoutEntryIDs, nil, named, []string{"allowed_to_push", "_destroy", "19.7", "19.6.2", "nothing was sent"}},
		{"a deploy key before Community Edition reads an id", lastWithoutEntryIDs, newKey, key, nil},
		{"an entry named by its id on Community Edition", communityVersion, nil, named, nil},
		{"an entry named by its id on an older Enterprise Edition", `{"version":"19.6.2-ee","enterprise":true}`, nil, named, nil},
		{"a removal without the entry's id", enterpriseVersion, nil, []BranchPermissionInput{{AccessLevel: new(40), Destroy: new(true)}}, []string{"allowed_to_push", "_destroy", "id"}},
		{"a deploy key on an older Community Edition", oldCommunityVersion, newKey, key, []string{"allowed_to_push", "18.11", "18.10.8", "nothing was sent"}},
		{"a deploy key on Community Edition", communityVersion, newKey, key, nil},
		{"a deploy key on an Enterprise Edition", `{"version":"18.0.0-ee","enterprise":true}`, newKey, key, nil},
		{"a deploy key on an instance of unknown build", "", newKey, key, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, gitlab := ruleGitLab{version: tc.version, writeStatus: http.StatusCreated, rule: `{"id":1,"name":"main","push_access_levels":[{"id":10,"access_level":40,"access_level_description":"ci","deploy_key_id":3}]}`}.client(t)
			_, err := ProtectedUpdate(t.Context(), client, ProtectedUpdateInput{ProjectID: "42", BranchName: "main", AllowedToPush: tc.update})
			answers := []error{err}
			if tc.protect != nil {
				_, err = Protect(t.Context(), client, ProtectInput{ProjectID: "42", BranchName: "main", AllowedToPush: tc.protect})
				answers = append(answers, err)
			}
			if len(tc.says) == 0 {
				if err = errors.Join(answers...); err != nil || gitlab.Sent() != int64(len(answers)) {
					t.Errorf("error = %v after %d write(s), want %d sent", err, gitlab.Sent(), len(answers))
				}
				return
			}
			if gitlab.Sent() != 0 {
				t.Errorf("%d request(s) were sent, want none", gitlab.Sent())
			}
			for _, answer := range answers {
				assertErrorSays(t, answer, tc.says)
			}
		})
	}
}

// assertErrorSays holds an error to saying each of the wants.
func assertErrorSays(t *testing.T, err error, wants []string) {
	t.Helper()
	for _, want := range wants {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to say %q", err, want)
		}
	}
}

// TestProtectInputs_AFieldTheirEntriesDoNotHave_IsExplained verifies what a
// caller is told of a field GitLab would answer with a bare 404 or drop: the id
// and _destroy of an entry in a new rule, which the update takes, and a deploy
// key among who may merge, which pushes alone.
func TestProtectInputs_AFieldTheirEntriesDoNotHave_IsExplained(t *testing.T) {
	entry := func(list, field string) map[string]any {
		return map[string]any{"project_id": "42", "branch_name": "main", list: []any{map[string]any{field: 7}}}
	}
	protect := func(params map[string]any) error {
		_, err := toolutil.UnmarshalParams[ProtectInput](params)
		return err
	}
	update := func(params map[string]any) error {
		_, err := toolutil.UnmarshalParams[ProtectedUpdateInput](params)
		return err
	}
	const newRule, pushAlone = "a new rule has none", "GitLab takes a deploy key for pushing alone"
	for _, tc := range []struct {
		name   string
		decode func(map[string]any) error
		params map[string]any
		want   string
	}{
		{"an id in a new rule", protect, entry("allowed_to_push", "id"), newRule},
		{"a removal in a new rule", protect, entry("allowed_to_merge", "_destroy"), newRule},
		{"a deploy key that merges in a new rule", protect, entry("allowed_to_merge", "deploy_key_id"), pushAlone},
		{"a deploy key that merges in an update", update, entry("allowed_to_merge", "deploy_key_id"), pushAlone},
		{"a field nobody has", update, entry("allowed_to_merge", "role"), `unknown field "role"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.decode(tc.params)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestProtectedBranchWrites_ARefusedEntry_NamesTheWayOfItsAction verifies that
// each write names what does the same on that instance: the protect has a param
// for a role, and the update has none, so a deploy key an older Community
// Edition cannot remove by its id is removed with the branches API.
func TestProtectedBranchWrites_ARefusedEntry_NamesTheWayOfItsAction(t *testing.T) {
	const levelParam, legacy = "push_access_level", "branch.legacy_protect"
	update := func(entry BranchPermissionInput) func(*gitlabclient.Client) error {
		return func(client *gitlabclient.Client) error {
			_, err := ProtectedUpdate(t.Context(), client, ProtectedUpdateInput{ProjectID: "42", BranchName: "main", AllowedToPush: []BranchPermissionInput{entry}})
			return err
		}
	}
	cases := []struct {
		name    string
		version string
		write   func(*gitlabclient.Client) error
		names   map[string]bool
	}{
		{"a protect whose entries are not read", oldCommunityVersion, func(client *gitlabclient.Client) error {
			_, err := Protect(t.Context(), client, ProtectInput{ProjectID: "42", BranchName: "main", AllowedToPush: []NewBranchPermissionInput{{DeployKeyID: new(int64(3))}}})
			return err
		}, map[string]bool{levelParam: true, legacy: false}},
		{"an update whose entries are not read", oldCommunityVersion, update(BranchPermissionInput{DeployKeyID: new(int64(3))}), map[string]bool{levelParam: false, legacy: false}},
		{"an update whose ids are not read", lastWithoutEntryIDs, update(BranchPermissionInput{ID: new(int64(10)), Destroy: new(true)}), map[string]bool{levelParam: false, legacy: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := ruleGitLab{version: tc.version, writeStatus: http.StatusCreated, rule: `{"id":1,"name":"main"}`}.client(t)
			err := tc.write(client)
			for name, want := range tc.names {
				if err == nil || strings.Contains(err.Error(), name) != want {
					t.Errorf("error = %v, want it to name %s = %t", err, name, want)
				}
			}
		})
	}
}

// TestProtectedUpdate_NotFound_NamesTheEntryAsTheOtherReason verifies the 404
// of an update: GitLab answers the same for a rule that is not there and for an
// entry id the rule does not have, and protecting the branch again is the
// answer to the first alone.
func TestProtectedUpdate_NotFound_NamesTheEntryAsTheOtherReason(t *testing.T) {
	const entryReason = "no entry with an id the call gives"
	for _, tc := range []struct {
		name    string
		entries []BranchPermissionInput
		want    bool
	}{
		{"an entry named by its id", []BranchPermissionInput{{ID: new(int64(99999)), Destroy: new(true)}}, true},
		{"no entry named", []BranchPermissionInput{{DeployKeyID: new(int64(3))}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
			}))
			_, err := ProtectedUpdate(t.Context(), client, ProtectedUpdateInput{ProjectID: "42", BranchName: "main", AllowedToPush: tc.entries})
			if err == nil || !strings.Contains(err.Error(), "branch.protect") || strings.Contains(err.Error(), entryReason) != tc.want {
				t.Errorf("error = %v, want it to name branch.protect and the entry = %t", err, tc.want)
			}
		})
	}
}

// TestFormatProtectedMarkdown_ARuleWithNoEntry verifies that a rule nobody may
// push or merge through is told as one, and that a rule with no unprotect entry
// is not: Maintainers unprotect it.
func TestFormatProtectedMarkdown_ARuleWithNoEntry(t *testing.T) {
	text := FormatProtectedMarkdown(ProtectedOutput{ID: 1, Name: "main", PushAccessLevels: []BranchAccessDescriptionOutput{}})
	for _, line := range []string{
		"- **Push Access Levels**: " + toolutil.ProtectedRefNobody + "\n",
		"- **Merge Access Levels**: " + toolutil.ProtectedRefNobody + "\n",
		"- **Unprotect Access Levels**: -\n",
	} {
		t.Run(line, func(t *testing.T) {
			if !strings.Contains(text, line) {
				t.Errorf("the card does not say %q:\n%s", line, text)
			}
		})
	}
}
