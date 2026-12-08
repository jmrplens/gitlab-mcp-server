// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestPermissionRefused_Statuses_AreThe401AndThe403Alone checks which answers
// read as GitLab refusing the token a step for lack of permission: a 403, and
// the 401 GitLab answers a merge the token may not make with. A 400, a 404, a
// 405, a 500 and a request that got no answer each still stop the run.
func TestPermissionRefused_Statuses_AreThe401AndThe403Alone(t *testing.T) {
	cases := []struct {
		status int
		want   bool
	}{
		{status: 401, want: true},
		{status: 403, want: true},
		{status: 200},
		{status: 400},
		{status: 404},
		{status: 405},
		{status: 500},
		{status: 0},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("HTTP %d", tc.status), func(t *testing.T) {
			if got := permissionRefused(answer{status: tc.status}); got != tc.want {
				t.Errorf("permissionRefused(HTTP %d) = %t, want %t", tc.status, got, tc.want)
			}
		})
	}
}

// TestNamespaceRefused_A400_IsARefusalOnlyOnTheNamespace checks the 400 a
// project creation is answered with reads as the account not allowed to
// create a project in the namespace only when GitLab's validation error names
// the namespace: a name already taken, a message that is a string, another
// field, a body that is not JSON and a status other than 400 are not.
func TestNamespaceRefused_A400_IsARefusalOnlyOnTheNamespace(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{name: "the namespace not valid", status: 400, body: `{"message":{"namespace":["is not valid"]}}`, want: true},
		{name: "the namespace and the name", status: 400, body: `{"message":{"name":["has already been taken"],"namespace":["is not valid"]}}`, want: true},
		{name: "the name already taken", status: 400, body: `{"message":{"name":["has already been taken"]}}`},
		{name: "a message that is a string", status: 400, body: `{"message":"name has already been taken"}`},
		{name: "the namespace with no error", status: 400, body: `{"message":{"namespace":[]}}`},
		{name: "a body that is not JSON", status: 400, body: `<html>`},
		{name: "a 422 naming the namespace", status: 422, body: `{"message":{"namespace":["is not valid"]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := namespaceRefused(answer{status: tc.status, body: []byte(tc.body)}); got != tc.want {
				t.Errorf("namespaceRefused(HTTP %d %s) = %t, want %t", tc.status, tc.body, got, tc.want)
			}
		})
	}
}

// TestGitRefusedFor_GitsWords_ReadAsARefusalOrArePassedOn checks git's
// failures are read as GitLab refusing a push or a clone for lack of
// permission only on GitLab's words for it or git's 403, naming the step, the
// project and git's words without the run's own prefix; that a token GitLab
// does not accept, any other failure and no failure are passed on as they
// are.
func TestGitRefusedFor_GitsWords_ReadAsARefusalOrArePassedOn(t *testing.T) {
	run := &provisioner{namespace: "acme"}
	cases := []struct {
		name    string
		err     error
		refused bool
	}{
		{name: "a push to a protected branch", err: errors.New("    ✗ git push: exit status 1: remote: GitLab: You are not allowed to push code to protected branches on this project."), refused: true},
		{name: "a push to a project", err: errors.New("    ✗ git push: exit status 128: remote: You are not allowed to push code to this project.\nfatal: unable to access 'x': The requested URL returned error: 403"), refused: true},
		{name: "a clone refused 403", err: errors.New("    ✗ git clone: exit status 128: fatal: unable to access 'x': The requested URL returned error: 403"), refused: true},
		{name: "a token GitLab does not accept", err: errors.New("    ✗ git push: exit status 128: remote: HTTP Basic: Access denied")},
		{name: "another failure", err: errors.New("    ✗ git push: exit status 128: fatal: stand-in refusal")},
		{name: "no failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run.gitRefusedFor(tc.err, "kg-fixtures", "push the branch b", "the Developer role or above in it")
			var refused *refusal
			if got := errors.As(err, &refused); got != tc.refused {
				t.Fatalf("gitRefusedFor(%v) = %v, a refusal %t, want %t", tc.err, err, got, tc.refused)
			}
			if !tc.refused {
				if !errors.Is(err, tc.err) {
					t.Errorf("gitRefusedFor(%v) = %v, want the error passed on as it is", tc.err, err)
				}
				return
			}
			assertSaysAll(t, "refusal", refused.Error(), "push the branch b", "acme/kg-fixtures", "git: git ", "the Developer role or above in it")
			if strings.Contains(refused.answer, "✗") {
				t.Errorf("refusal answer %q keeps the run's own prefix", refused.answer)
			}
		})
	}
}

// TestWithhold_ARefusal_IsRecordedAndAnyOtherErrorIsNot checks a refusal is
// recorded as an undone step, said on the run's error output with the
// permission it takes, and listed by the summary, while another error and no
// error are left for the caller and record nothing.
func TestWithhold_ARefusal_IsRecordedAndAnyOtherErrorIsNot(t *testing.T) {
	var errOut, summary bytes.Buffer
	run := &provisioner{namespace: "acme", errOut: &errOut}
	refused := run.refusedFor(answer{status: 403, body: []byte(`{"message":"403 Forbidden"}`)}, "kg-fixtures", "set the visibility from private to public", "the Maintainer role or above in it")

	if !run.withhold(refused) {
		t.Fatalf("withhold(%v) = false, want the refusal recorded", refused)
	}
	if run.withhold(errors.New("boom")) || run.withhold(nil) {
		t.Error("withhold recorded an error that is not a refusal")
	}
	run.skipDependent("kg-fixtures", "merge the fixture merge request", "the commit was refused")
	run.reportUndone(&summary)

	if len(run.undone) != 2 {
		t.Fatalf("undone = %+v, want the refusal and the step depending on it", run.undone)
	}
	assertSaysAll(t, "error output", errOut.String(),
		"GitLab refused to set the visibility from private to public in acme/kg-fixtures (HTTP 403",
		"the Maintainer role or above in it; carrying on",
		"not attempted: to merge the fixture merge request in acme/kg-fixtures, since the commit was refused")
	assertSaysAll(t, "summary", summary.String(),
		"Not done (2):",
		"  - acme/kg-fixtures: to set the visibility from private to public: GitLab refused it (HTTP 403",
		"  - acme/kg-fixtures: to merge the fixture merge request: not attempted, since the commit was refused")
	if run.refusedFor(answer{status: 500}, "kg-fixtures", "x", "y") != nil {
		t.Error("refusedFor read a 500 as a refusal of the token's permission")
	}
}

// assertSaysAll fails the test for every one of want that text, named what,
// does not hold.
func assertSaysAll(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, said := range want {
		if !strings.Contains(text, said) {
			t.Errorf("%s does not say %q:\n%s", what, said, text)
		}
	}
}
