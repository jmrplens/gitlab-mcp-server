// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package apilive

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestRoute_Authentication_DecodesAsTheIntrospectionWritesIt decodes a route
// the way introspect.rb writes one at schema version 7, the issue links of
// 19.6.1, beside one that carries no authentication, and holds what a reader
// takes from each: the first refuses an anonymous request, through the class
// filter, and the second does not.
func TestRoute_Authentication_DecodesAsTheIntrospectionWritesIt(t *testing.T) {
	const raw = `[
	 {"method": "GET", "path": "/api/:version/projects/:id/issues/:issue_iid/links",
	  "authentication": {"at": "before", "calls": ["authenticate!"], "file": "lib/api/issue_links.rb", "line": 7,
	   "text": "before { authenticate! }"}},
	 {"method": "GET", "path": "/api/:version/projects/:id/issues/:issue_iid"}
	]`
	var routes []Route
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		t.Fatalf("decode: %v", err)
	}

	links, issue := routes[0], routes[1]
	want := Authentication{At: AuthenticatedBefore, Calls: []string{HelperAuthenticate}, File: "lib/api/issue_links.rb", Line: 7, Text: "before { authenticate! }"}
	if links.Authentication == nil || !slices.Equal(links.Authentication.Calls, want.Calls) ||
		links.Authentication.At != want.At || links.Authentication.File != want.File ||
		links.Authentication.Line != want.Line || links.Authentication.Text != want.Text {
		t.Errorf("the issue links authentication = %+v, want %+v", links.Authentication, want)
	}
	if !links.Authenticates() {
		t.Error("the issue links do not authenticate, and their class opens with before { authenticate! }")
	}
	if issue.Authenticates() {
		t.Error("the issue read authenticates, and it carries no authentication")
	}
	if got := (Document{Routes: routes}).AuthenticatingRoutes(); got != 1 {
		t.Errorf("AuthenticatingRoutes() = %d, want 1", got)
	}
}

// TestAuthentication_EndsAtARefusal_ReadsTheLastCallOfTheChain holds what
// makes a chain an authentication: its last call is one of the two helpers
// that refuse an anonymous request, whatever the calls above it are, and a
// chain naming nothing, or ending at a helper that only authorizes, is not.
func TestAuthentication_EndsAtARefusal_ReadsTheLastCallOfTheChain(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name     string
		calls    []string
		terminal string
		refuses  bool
	}{
		{name: "authenticate! called by the filter", calls: []string{"authenticate!"}, terminal: "authenticate!", refuses: true},
		{name: "authenticate! reached through a helper", calls: []string{"authenticated_as_admin!", "authenticate!"}, terminal: "authenticate!", refuses: true},
		{name: "authenticate_non_get!", calls: []string{"authenticate_non_get!"}, terminal: "authenticate_non_get!", refuses: true},
		{name: "a helper that only authorizes", calls: []string{"authorize_read_issues!"}, terminal: "authorize_read_issues!"},
		{name: "authenticate! above the last call does not count", calls: []string{"authenticate!", "audit!"}, terminal: "audit!"},
		{name: "no call at all"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			site := Authentication{Calls: testCase.calls}
			if got := site.Terminal(); got != testCase.terminal {
				t.Errorf("Terminal() = %q, want %q", got, testCase.terminal)
			}
			if got := site.EndsAtARefusal(); got != testCase.refuses {
				t.Errorf("EndsAtARefusal() = %t, want %t", got, testCase.refuses)
			}
		})
	}
}

// TestAuthenticatedAt_ListsThePlacesInGrapesOrder holds the places to the
// order Grape::Endpoint#run runs them in, which is the order introspect.rb
// looks for the first refusal in.
func TestAuthenticatedAt_ListsThePlacesInGrapesOrder(t *testing.T) {
	t.Parallel()
	want := []string{"before", "before_validation", "after_validation", "endpoint"}
	if got := AuthenticatedAt(); !slices.Equal(got, want) {
		t.Errorf("AuthenticatedAt() = %q, want %q", got, want)
	}
}
