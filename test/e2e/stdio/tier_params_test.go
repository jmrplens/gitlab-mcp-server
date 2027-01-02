// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// tier_params_test.go drives the answer a call gets for a param the tier
// left out of a served action's schema, over the real binary on stdio (issue
// 1239): the tier it needs, on each surface, before anything is sent.
package stdioe2e

import (
	"strings"
	"testing"
)

// TestTierParams_APremiumParamOnAFreeInstanceIsAnsweredWithItsTier scopes a
// board list to an assignee on a pinned Free instance on each surface: the
// individual one, where the SDK refused the param as an unexpected property,
// the meta one, where it was sent, and the dynamic one, where it was listed
// among the unknown params.
func TestTierParams_APremiumParamOnAFreeInstanceIsAnsweredWithItsTier(t *testing.T) {
	const scoped = `"project_id":"42","board_id":7,"assignee_id":5`
	cases := []struct {
		surface string
		call    string
		opens   string
	}{
		{surface: "individual", call: `{"name":"gitlab_board_list_create","arguments":{` + scoped + `}}`, opens: "gitlab_board_list_create: "},
		{surface: "meta", call: `{"name":"gitlab_project","arguments":{"action":"board_list_create","params":{` + scoped + `}}}`, opens: "gitlab_project/board_list_create: "},
		{surface: "dynamic", call: `{"name":"gitlab_execute_action","arguments":{"action":"project.board_list_create","params":{` + scoped + `}}}`, opens: "gitlab_execute_action/project.board_list_create: "},
	}
	for _, tc := range cases {
		t.Run(tc.surface, func(t *testing.T) {
			env := baseEnv(startFakeGitLab(t).URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			env["GITLAB_MCP_TIER"] = "free"
			s := startSession(t, env)

			text := resultText(t, s.call(t, request(1, "tools/call", tc.call)))
			want := tc.opens + `param "assignee_id" needs GitLab Premium or Ultimate, and this deployment is configured for GitLab Free, so the action's schema at this tier leaves it out and nothing was sent.`
			if !strings.HasPrefix(text, want) {
				t.Errorf("the answer %q does not begin %q", text, want)
			}
		})
	}
}

// TestTierParams_APremiumMemberOfAnObjectIsAnsweredWithItsTier creates a
// saved view whose filters hold a weight on a pinned Free instance on each
// surface: a filter below the root of the params, which every surface served
// and sent.
func TestTierParams_APremiumMemberOfAnObjectIsAnsweredWithItsTier(t *testing.T) {
	const view = `"namespace_path":"g","name":"v","filters":{"state":"opened","not":{"weight":"3"}}`
	cases := []struct {
		surface string
		call    string
		opens   string
	}{
		{surface: "individual", call: `{"name":"gitlab_work_item_saved_view_create","arguments":{` + view + `}}`, opens: "gitlab_work_item_saved_view_create: "},
		{surface: "meta", call: `{"name":"gitlab_issue","arguments":{"action":"work_item_saved_view_create","params":{` + view + `}}}`, opens: "gitlab_issue/work_item_saved_view_create: "},
		{surface: "dynamic", call: `{"name":"gitlab_execute_action","arguments":{"action":"issue.work_item_saved_view_create","params":{` + view + `}}}`, opens: "gitlab_execute_action/issue.work_item_saved_view_create: "},
	}
	for _, tc := range cases {
		t.Run(tc.surface, func(t *testing.T) {
			env := baseEnv(startFakeGitLab(t).URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			env["GITLAB_MCP_TIER"] = "free"
			s := startSession(t, env)

			text := resultText(t, s.call(t, request(1, "tools/call", tc.call)))
			want := tc.opens + `param "filters.not.weight" needs GitLab Premium or Ultimate, and this deployment is configured for GitLab Free`
			if !strings.HasPrefix(text, want) {
				t.Errorf("the answer %q does not begin %q", text, want)
			}
		})
	}
}

// TestTierParams_APremiumValueOfAParamIsAnsweredWithItsTier links two issues
// with the type a license pays for on a pinned Free instance on each surface.
// Every surface listed the type there and sent it.
func TestTierParams_APremiumValueOfAParamIsAnsweredWithItsTier(t *testing.T) {
	const link = `"project_id":"42","issue_iid":1,"target_project_id":"42","target_issue_iid":"2","link_type":"blocks"`
	cases := []struct {
		surface string
		call    string
		opens   string
	}{
		{surface: "individual", call: `{"name":"gitlab_issue_link_create","arguments":{` + link + `}}`, opens: "gitlab_issue_link_create: "},
		{surface: "meta", call: `{"name":"gitlab_issue","arguments":{"action":"link_create","params":{` + link + `}}}`, opens: "gitlab_issue/link_create: "},
		{surface: "dynamic", call: `{"name":"gitlab_execute_action","arguments":{"action":"issue.link_create","params":{` + link + `}}}`, opens: "gitlab_execute_action/issue.link_create: "},
	}
	for _, tc := range cases {
		t.Run(tc.surface, func(t *testing.T) {
			env := baseEnv(startFakeGitLab(t).URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			env["GITLAB_MCP_TIER"] = "free"
			s := startSession(t, env)

			text := resultText(t, s.call(t, request(1, "tools/call", tc.call)))
			want := tc.opens + `param "link_type=blocks" needs GitLab Premium or Ultimate, and this deployment is configured for GitLab Free, so the action's schema at this tier leaves it out and nothing was sent.`
			if !strings.HasPrefix(text, want) {
				t.Errorf("the answer %q does not begin %q", text, want)
			}
		})
	}
}

// protectBranchSurfaces is how each surface spells a call of branch.protect
// around its params.
var protectBranchSurfaces = []struct {
	surface string
	opens   string
	closes  string
}{
	{surface: "individual", opens: `{"name":"gitlab_branch_protect","arguments":{`, closes: `}}`},
	{surface: "meta", opens: `{"name":"gitlab_branch","arguments":{"action":"protect","params":{`, closes: `}}}`},
	{surface: "dynamic", opens: `{"name":"gitlab_execute_action","arguments":{"action":"branch.protect","params":{`, closes: `}}}`},
}

// TestTierParams_AFieldANewRuleLacksIsAnsweredWithTheReason protects a branch
// with an entry that names its id on each surface. A rule being created has no
// entry to name, and each surface says so, the individual one too, where the
// SDK called the field an unexpected property and said no more.
func TestTierParams_AFieldANewRuleLacksIsAnsweredWithTheReason(t *testing.T) {
	for _, tc := range protectBranchSurfaces {
		t.Run(tc.surface, func(t *testing.T) {
			env := baseEnv(startFakeGitLab(t).URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			s := startSession(t, env)

			call := tc.opens + `"project_id":"42","branch_name":"main","allowed_to_push":[{"id":7,"deploy_key_id":5}]` + tc.closes
			text := resultText(t, s.call(t, request(1, "tools/call", call)))
			if !strings.Contains(text, `unknown field "id"`) || !strings.Contains(text, "a new rule has none") {
				t.Errorf("the answer %q does not name the field and say that a new rule has none", text)
			}
		})
	}
}

// TestTierParams_AnEmptyPremiumMemberIsNotSentAndRefusesNothing protects a
// branch on an Enterprise Edition instance pinned to Free, which takes a role in
// an entry, with an entry whose paid member is null, an empty text or an empty
// list, the way a client fills an object whole, on each surface: nothing would
// be sent for it, so the call runs. The individual surface's schema does not
// hold the member, and the SDK refused it as an unexpected property; the
// decoder behind the other two refused a text and a list given for a number.
func TestTierParams_AnEmptyPremiumMemberIsNotSentAndRefusesNothing(t *testing.T) {
	assertEmptyMemberLetsProtectRun(t, "ee", `"access_level":40,"user_id":null,"member_role_id":`)
}

// TestTierParams_AnEmptyMemberOfTheBuildIsNotSentAndRefusesNothing is the same
// call on a Community Edition instance, for the member only the Enterprise
// Edition build takes: an entry for a deploy key, which Community Edition does
// take, with an empty role beside it.
func TestTierParams_AnEmptyMemberOfTheBuildIsNotSentAndRefusesNothing(t *testing.T) {
	assertEmptyMemberLetsProtectRun(t, "ce", `"deploy_key_id":5,"access_level":`)
}

// assertEmptyMemberLetsProtectRun protects a branch on each surface of a
// pinned Free instance of the build given with one push entry, whose last
// member is left open in entry and filled with each empty value, and holds
// GitLab to being asked once for each. The instance reports a release whose
// Community Edition reads the list, which one before 18.11 does not.
func assertEmptyMemberLetsProtectRun(t *testing.T, build, entry string) {
	t.Helper()
	for _, tc := range protectBranchSurfaces {
		t.Run(tc.surface, func(t *testing.T) {
			fake := startFakeGitLab(t)
			fake.build, fake.version = build, "19.7.0"
			env := baseEnv(fake.URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			env["GITLAB_MCP_TIER"] = "free"
			s := startSession(t, env)

			for index, empty := range []string{`null`, `""`, `[]`} {
				t.Run(empty, func(t *testing.T) {
					fake.branchesProtected.Store(0)
					protect := `"project_id":"42","branch_name":"main","allowed_to_push":[{` + entry + empty + `}]`
					text := resultText(t, s.call(t, request(index+1, "tools/call", tc.opens+protect+tc.closes)))
					if got := fake.branchesProtected.Load(); got != 1 {
						t.Errorf("GitLab was asked %d times, want once; the answer was %q", got, text)
					}
				})
			}
		})
	}
}
