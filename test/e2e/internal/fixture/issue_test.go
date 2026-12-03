// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// issue_test.go drives the issue, label and milestone builders against the
// stub: one create each, scoped to the run and to the test that asked, and the
// object a case addresses read back from GitLab's answer.

package fixture

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestTrackerBuilders_Created_ReturnWhatGitLabAnswered drives the three
// builders against the stub: each sends its one create into the project,
// naming the test in the description, and returns the object GitLab answered.
func TestTrackerBuilders_Created_ReturnWhatGitLabAnswered(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		created map[string]any
		run     func(e *harness.Env) any
		want    any
		// scoped is the field the builder names the object in with the run's
		// scoping; empty for the issue, whose title is sent as given, since
		// it lives in a project the run already scoped.
		scoped string
	}{
		{
			name: "issue", path: "/api/v4/projects/2/issues",
			created: map[string]any{"id": 40, "iid": 4, "title": "a bug"},
			run:     func(e *harness.Env) any { return NewIssue(e, Project{ID: 2}, "a bug") },
			want:    Issue{IID: 4, ID: 40, Title: "a bug"},
		},
		{
			name: "label", path: "/api/v4/projects/2/labels",
			created: map[string]any{"id": 5, "name": "triage", "color": labelColor},
			run:     func(e *harness.Env) any { return NewLabel(e, Project{ID: 2}, "triage") },
			want:    Label{ID: 5, Name: "triage", Color: labelColor},
			scoped:  "name",
		},
		{
			name: "milestone", path: "/api/v4/projects/2/milestones",
			created: map[string]any{"id": 6, "iid": 1, "title": "sprint"},
			run:     func(e *harness.Env) any { return NewMilestone(e, Project{ID: 2}, "sprint") },
			want:    Milestone{ID: 6, IID: 1, Title: "sprint"},
			scoped:  "title",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, e := detachedStub(t)
			stub.answers(http.MethodPost, tc.path, stubCreated(tc.created))

			if got := tc.run(e); got != tc.want {
				t.Errorf("the %s builder = %+v, want %+v", tc.name, got, tc.want)
			}
			requireSent(t, stub, "POST "+tc.path)
			body := stub.recordedRequests()[0].Body
			if description, _ := body["description"].(string); !strings.Contains(description, t.Name()) {
				t.Errorf("the %s was described as %q, want it to name the test %s", tc.name, description, t.Name())
			}
			if tc.scoped == "" {
				if title := body["title"]; title != tc.created["title"] {
					t.Errorf("the %s was asked for as %v, want the title as given, %v", tc.name, title, tc.created["title"])
				}
				return
			}
			if name, _ := body[tc.scoped].(string); !isScopedName(name, tc.created[tc.scoped].(string), e) {
				t.Errorf("the %s was asked for as %q, want a run-scoped name", tc.name, name)
			}
		})
	}
}
