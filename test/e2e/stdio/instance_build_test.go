// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// instance_build_test.go drives what the build of the instance decides, over
// the real binary on stdio: what only GitLab Enterprise Edition has is served
// where the instance is one, licensed or not, and refused with its reason where
// it is Community Edition or says nothing (ADR-0028). Community Edition ignores
// a filter it does not have, so before this a listing filtered by who approved
// it came back whole, as if every request had matched.
package stdioe2e

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// approvedByMe is the call this file is about: a listing with a filter only an
// Enterprise Edition build reads.
const approvedByMe = `"project_id":"42","approved_by_ids":["7"]`

// The two answers to it, and to an action only that build has, on an instance
// that is Community Edition and on one that did not say.
const (
	needsEnterprise = "needs GitLab Enterprise Edition"
	isCommunity     = "this GitLab is Community Edition, which does not have it"
	isUnread        = "this server could not read whether this GitLab is Community or Enterprise Edition"
)

// TestInstanceBuild_AFilterCommunityEditionIgnores_IsRefusedOnEverySurface
// lists merge requests by who approved them on Community Edition. The answer
// names the param and the build, and nothing reaches GitLab.
func TestInstanceBuild_AFilterCommunityEditionIgnores_IsRefusedOnEverySurface(t *testing.T) {
	cases := []struct {
		surface string
		call    string
		opens   string
	}{
		{surface: "individual", call: `{"name":"gitlab_mr_list","arguments":{` + approvedByMe + `}}`, opens: "gitlab_mr_list: "},
		{surface: "meta", call: `{"name":"gitlab_merge_request","arguments":{"action":"list","params":{` + approvedByMe + `}}}`, opens: "gitlab_merge_request/list: "},
		{surface: "dynamic", call: `{"name":"gitlab_execute_action","arguments":{"action":"merge_request.list","params":{` + approvedByMe + `}}}`, opens: "gitlab_execute_action/merge_request.list: "},
	}
	for _, tc := range cases {
		t.Run(tc.surface, func(t *testing.T) {
			fake := startFakeGitLab(t)
			fake.build = "ce"
			env := baseEnv(fake.URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = tc.surface
			s := startSession(t, env)

			text := resultText(t, s.call(t, request(1, "tools/call", tc.call)))
			if want := tc.opens + `param "approved_by_ids" ` + needsEnterprise + ", and " + isCommunity; !strings.HasPrefix(text, want) {
				t.Errorf("the answer %q does not begin %q", text, want)
			}
			select {
			case query := <-fake.mergeRequestQueries:
				t.Errorf("GitLab was asked for the merge requests with %q, want no request", query)
			default:
			}
		})
	}
}

// TestInstanceBuild_EnterpriseEditionWithoutALicense_IsServedWhatItHas makes
// the same call, and reads the license, on an Enterprise Edition instance that
// has none: the filter reaches GitLab, and the license read reaches it too.
func TestInstanceBuild_EnterpriseEditionWithoutALicense_IsServedWhatItHas(t *testing.T) {
	fake := startFakeGitLab(t)
	fake.build = "ee"
	s := startSession(t, baseEnv(fake.URL))

	text := resultText(t, s.call(t, request(1, "tools/call", `{"name":"gitlab_execute_action","arguments":{"action":"merge_request.list","params":{`+approvedByMe+`}}}`)))
	if strings.Contains(text, needsEnterprise) {
		t.Errorf("an Enterprise Edition instance refused its own filter: %q", text)
	}
	select {
	case raw := <-fake.mergeRequestQueries:
		query, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatalf("the listing's query %q does not parse: %v", raw, err)
		}
		if got := query["approved_by_ids[]"]; len(got) != 1 || got[0] != "7" {
			t.Errorf("GitLab was sent %q, want approved_by_ids[]=7", raw)
		}
	default:
		t.Errorf("GitLab was not asked for the merge requests; the answer was %q", text)
	}

	before := fake.licenseReads.Load()
	license := resultText(t, s.call(t, request(2, "tools/call", `{"name":"gitlab_execute_action","arguments":{"action":"admin.license_get","params":{}}}`)))
	if fake.licenseReads.Load() == before || strings.Contains(license, needsEnterprise) {
		t.Errorf("admin.license_get did not reach an Enterprise Edition instance: %q", license)
	}
}

// TestInstanceBuild_WhatAnAdministratorOpensAndWhatGitLabDotComHas_SaysSo calls
// an action, a param and an integration on an unlicensed instance of each build
// on every surface. The first two are paid features registration features open
// without a license, so Enterprise Edition is served them, and Community
// Edition is told both ways it could have them; the integration is GitLab.com's
// alone, so neither is offered it and both are told so.
func TestInstanceBuild_WhatAnAdministratorOpensAndWhatGitLabDotComHas_SaysSo(t *testing.T) {
	const (
		opened = "GitLab Enterprise Edition has it with a Premium or Ultimate license, or without one once an administrator turns on registration features."
		saas   = "GitLab serves it on GitLab.com alone, so nothing the operator changes gives it to this instance."
	)
	probes := []instanceProbe{
		{
			name: "a group wiki", action: "group.wiki_list", tool: "gitlab_group_wiki_list", meta: "gitlab_group", params: `{"group_id":"42"}`,
			refused: "needs GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on", onCommunity: opened,
		},
		{
			name: "a pull mirror", action: "project.update", tool: "gitlab_project_update", meta: "gitlab_project", params: `{"project_id":"42","mirror":true}`,
			refused: `"mirror" needs GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on`, onCommunity: opened,
		},
		{
			name: "a Google Cloud integration", action: "project.integration_set", tool: "gitlab_set_integration", meta: "gitlab_project",
			params:  `{"project_id":"42","slug":"google-cloud-platform-artifact-registry"}`,
			refused: `needs GitLab.com, and this instance is not GitLab.com`, onCommunity: saas, enterprise: saas,
		},
	}
	for _, build := range []string{"ce", "ee"} {
		for _, surface := range []string{"individual", "meta", "dynamic"} {
			fake := startFakeGitLab(t)
			fake.build = build
			env := baseEnv(fake.URL)
			env["GITLAB_MCP_TOOL_SURFACE"] = surface
			s := startSession(t, env)

			for id, probe := range probes {
				if build == "ce" && surface == "individual" && probe.action == "group.wiki_list" {
					// The tool is registered nowhere there, and the SDK answers it as unknown.
					continue
				}
				t.Run(build+" "+surface+" "+probe.name, func(t *testing.T) {
					probe.assert(t, build, resultText(t, s.call(t, request(id+1, "tools/call", probe.call(surface)))))
				})
			}
		}
	}
}

// instanceProbe is a call and what an unlicensed instance of each build
// answers it with: the refusal, and what it says beside it on Community and on
// Enterprise Edition, empty where the build serves the call.
type instanceProbe struct {
	name                    string
	action, tool, meta      string
	params                  string
	refused                 string
	onCommunity, enterprise string
}

// assert checks the answer an instance of a build gave the probe.
func (p instanceProbe) assert(t *testing.T, build, text string) {
	t.Helper()
	want := p.enterprise
	if build == "ce" {
		want = p.onCommunity
	}
	if refused := strings.Contains(text, p.refused); refused != (want != "") {
		t.Fatalf("the answer %q is refused with %q = %t, want %t", text, p.refused, refused, want != "")
	}
	if !strings.Contains(text, want) {
		t.Errorf("the answer %q does not say %q", text, want)
	}
}

// call is the tools/call params of the probe on a surface.
func (p instanceProbe) call(surface string) string {
	switch surface {
	case "individual":
		return `{"name":"` + p.tool + `","arguments":` + p.params + `}`
	case "meta":
		_, name, _ := strings.Cut(p.action, ".")
		return `{"name":"` + p.meta + `","arguments":{"action":"` + name + `","params":` + p.params + `}}`
	default:
		return `{"name":"gitlab_execute_action","arguments":{"action":"` + p.action + `","params":` + p.params + `}}`
	}
}

// TestInstanceBuild_WhatTheInstanceSays_DecidesThePinToo reads the license,
// which only an Enterprise Edition build has, and the epics of a group, which
// need Premium, on each instance and under each pin. A paid pin cannot make a
// Community Edition a paid one, and is taken at its word where nothing says
// which it is; a Free one there goes without what the build decides.
func TestInstanceBuild_WhatTheInstanceSays_DecidesThePinToo(t *testing.T) {
	const (
		served  = ""
		noTier  = "needs GitLab Premium or Ultimate"
		pinLost = "the pinned licensing tier is one this instance cannot have: it is GitLab Community Edition"
	)
	cases := []struct {
		name    string
		build   string
		tier    string
		license string
		epics   string
		warns   string
	}{
		{name: "Community Edition pinned to Ultimate", build: "ce", tier: "ultimate", license: isCommunity, epics: noTier, warns: pinLost},
		{name: "Community Edition pinned to ce", build: "ce", tier: "ce", license: isCommunity, epics: noTier},
		{name: "Enterprise Edition pinned to ce", build: "ee", tier: "ce", license: served, epics: noTier},
		{name: "Enterprise Edition pinned to Ultimate", build: "ee", tier: "ultimate", license: served, epics: served},
		{name: "an unread build pinned to Ultimate", tier: "ultimate", license: served, epics: served, warns: "the pinned tier is served as given until the instance says"},
		{name: "an unread build pinned to Free", tier: "free", license: isUnread, epics: noTier, warns: "could not read whether this GitLab is Community or Enterprise Edition"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := startFakeGitLab(t)
			fake.build = tc.build
			env := baseEnv(fake.URL)
			env["GITLAB_MCP_TIER"] = tc.tier
			s := startSession(t, env)

			for id, probe := range []struct{ action, params, want string }{
				{action: "admin.license_get", params: `{}`, want: tc.license},
				{action: "group.epic_list", params: `{"full_path":"g"}`, want: tc.epics},
			} {
				t.Run(probe.action, func(t *testing.T) {
					text := resultText(t, s.call(t, request(id+1, "tools/call",
						`{"name":"gitlab_execute_action","arguments":{"action":"`+probe.action+`","params":`+probe.params+`}}`)))
					withheld := strings.Contains(text, "is not available")
					if probe.want == served && withheld {
						t.Errorf("%s was withheld with %q, want it served", probe.action, text)
					}
					if probe.want != served && (!withheld || !strings.Contains(text, probe.want)) {
						t.Errorf("%s was answered %q, want it withheld with %q", probe.action, text, probe.want)
					}
				})
			}
			if tc.warns != "" {
				s.waitForStderr(t, tc.warns, 20*time.Second)
			}
		})
	}
}

// TestInstanceBuild_AnInstanceThatAnswersLate_SaysWhatItIsServedMeanwhile starts
// the server against an instance that is not up yet, once with each kind of
// tier setting, and reads what the start says of the build it could not read.
// The instance then comes up, and the ask a minute later settles it. On
// Enterprise Edition a tier written "ce" is served what that build has and told
// once that it names no build, and a pinned Ultimate is kept; on Community
// Edition a pinned Ultimate is lost, which is said, and what it was served
// meanwhile is withheld. The cases run beside one another, since each waits out
// that minute.
func TestInstanceBuild_AnInstanceThatAnswersLate_SaysWhatItIsServedMeanwhile(t *testing.T) {
	t.Parallel()
	const (
		withheld = "the actions and params only an Enterprise Edition build has are withheld until the instance says"
		asGiven  = "the pinned tier is served as given until the instance says, and as Free if it is Community Edition"
	)
	cases := []struct {
		name    string
		build   string
		tier    string
		warns   string
		settled string
		// license is what the answer to the read of the license holds when it is
		// withheld, and empty when it is served.
		license string
	}{
		{name: "no tier named", build: "ee", warns: withheld, settled: "moved the stdio tool catalog to the tier its re-detection resolved"},
		{name: "a tier written ce", build: "ee", tier: "ce", warns: withheld, settled: "it names the licensing tier and not the build"},
		{name: "pinned to Ultimate", build: "ee", tier: "ultimate", warns: asGiven, settled: "answered whole and what is served is kept"},
		{name: "pinned to Ultimate on Community Edition", build: "ce", tier: "ultimate", warns: asGiven, settled: "the pinned licensing tier is one this instance cannot have", license: isCommunity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := startFakeGitLab(t)
			fake.build = tc.build
			fake.down.Store(true)
			env := baseEnv(fake.URL)
			if tc.tier != "" {
				env["GITLAB_MCP_TIER"] = tc.tier
			}
			s := startSession(t, env)
			if _, listed := s.call(t, request(1, "tools/list", ""))["result"]; !listed {
				t.Fatal("tools/list was not answered on a start the instance did not answer")
			}
			s.waitForStderr(t, tc.warns, 30*time.Second)

			fake.down.Store(false)
			s.waitForStderr(t, tc.settled, 100*time.Second)
			read := `{"name":"gitlab_execute_action","arguments":{"action":"admin.license_get","params":{}}}`
			text := resultText(t, s.call(t, request(2, "tools/call", read)))
			if withheldNow := strings.Contains(text, "is not available"); withheldNow != (tc.license != "") || !strings.Contains(text, tc.license) {
				t.Errorf("admin.license_get was answered %q once the instance said which build it is, want it withheld = %t with %q", text, tc.license != "", tc.license)
			}
		})
	}
}
