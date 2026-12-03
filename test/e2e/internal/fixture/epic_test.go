// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// epic_test.go drives the pure halves of the epic builders: the three
// identifier translations the GraphQL documents need, which are where a
// mistake would send a mutation at the wrong object and read as GitLab
// refusing something it never saw.

package fixture

import (
	"testing"
)

// The GraphQL answers the epic builders' tests script.
const (
	epicCreated = `{"data":{"workItemCreate":{"workItem":{"id":"gid://gitlab/WorkItem/77","iid":"5","title":"roadmap",` +
		`"workItemType":{"name":"Epic"}},"errors":[]}}}`
	epicNoteCreated = `{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/91",` +
		`"discussion":{"id":"gid://gitlab/Discussion/abc123"}},"errors":[]}}}`
	issueAsWorkItem = `{"data":{"namespace":{"workItem":{"id":"gid://gitlab/WorkItem/88","iid":"4","title":"t",` +
		`"workItemType":{"name":"Issue"}}}}}`
	epicChildAssigned = `{"data":{"workItemUpdate":{"workItem":{"id":"gid://gitlab/WorkItem/77"},"errors":[]}}}`
)

// TestNewEpic_Created_ReturnsTheEpicOfTheGroup drives the epic builder against
// the stub: one work item creation in the group, and the epic it answered,
// addressed by the group's path.
func TestNewEpic_Created_ReturnsTheEpicOfTheGroup(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() { stub.graphqlAnswers = []string{epicCreated} })

	got := NewEpic(e, Group{Path: "e2e-group"}, "roadmap")

	if want := (Epic{IID: 5, ID: 77, Title: "roadmap", GroupPath: "e2e-group"}); got != want {
		t.Errorf("NewEpic() = %+v, want %+v", got, want)
	}
}

// TestNewEpicNote_Created_ReadsTheNoteAndItsDiscussion drives the note
// builder against the stub: one note on the epic's work item, read back as
// the note's number and its discussion's hexadecimal identifier.
func TestNewEpicNote_Created_ReadsTheNoteAndItsDiscussion(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() { stub.graphqlAnswers = []string{epicNoteCreated} })

	got := NewEpicNote(e, Epic{ID: 77, IID: 5, GroupPath: "e2e-group"})

	if want := (EpicNote{ID: 91, DiscussionID: "abc123", Body: epicNoteBody}); got != want {
		t.Errorf("NewEpicNote() = %+v, want %+v", got, want)
	}
	stub.configure(func() {
		if noteable := stub.graphqlVariables[0]["noteableId"]; noteable != "gid://gitlab/WorkItem/77" {
			t.Errorf("the note was written on %v, want the epic's work item", noteable)
		}
	})
}

// TestAssignIssueToEpic_Assigned_MakesTheIssueAChildOfTheEpic drives the
// assignment against the stub: the issue read as a work item, then one
// hierarchy update naming it as the epic's child.
func TestAssignIssueToEpic_Assigned_MakesTheIssueAChildOfTheEpic(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() { stub.graphqlAnswers = []string{issueAsWorkItem, epicChildAssigned} })

	AssignIssueToEpic(e, Epic{ID: 77, IID: 5}, Project{Path: "group/project"}, Issue{IID: 4})

	stub.configure(func() {
		if len(stub.graphqlVariables) != 2 {
			t.Fatalf("the assignment sent %d documents, want the read and the update", len(stub.graphqlVariables))
		}
		update := stub.graphqlVariables[1]
		children, _ := update["childrenIds"].([]any)
		if update["id"] != "gid://gitlab/WorkItem/77" || len(children) != 1 || children[0] != "gid://gitlab/WorkItem/88" {
			t.Errorf("the update sent %v, want the issue's work item as the epic's one child", update)
		}
	})
}

// TestWorkItemGID_SpellsTheGlobalID checks the one spelling every work item
// mutation takes.
func TestWorkItemGID_SpellsTheGlobalID(t *testing.T) {
	if got := workItemGID(42); got != "gid://gitlab/WorkItem/42" {
		t.Errorf("workItemGID(42) = %q, want the work item global id", got)
	}
}

// TestGidNumber_ReadsTheNumberOrRefuses covers both endings: a global id gives
// its number, and anything else is an error rather than a zero, since a zero
// note identifier would send a case to an endpoint about nothing.
func TestGidNumber_ReadsTheNumberOrRefuses(t *testing.T) {
	cases := []struct {
		name    string
		gid     string
		want    int64
		wantErr bool
	}{
		{name: "a note", gid: "gid://gitlab/Note/91", want: 91},
		{name: "a discussion note", gid: "gid://gitlab/DiscussionNote/7", want: 7},
		{name: "no slash", gid: "91", wantErr: true},
		{name: "nothing after the slash", gid: "gid://gitlab/Note/", wantErr: true},
		{name: "not a number", gid: "gid://gitlab/Note/abc", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := gidNumber(tc.gid)
			if (err != nil) != tc.wantErr {
				t.Fatalf("gidNumber(%q) error = %v, wantErr = %t", tc.gid, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Errorf("gidNumber(%q) = %d, want %d", tc.gid, got, tc.want)
			}
		})
	}
}

// TestDiscussionHex_ReadsTheIdentifierTheActionsTake checks that a discussion
// is handed to a case as the hexadecimal identifier GitLab's own listings
// show, and that a value that is not a global id is handed back untouched
// rather than truncated.
func TestDiscussionHex_ReadsTheIdentifierTheActionsTake(t *testing.T) {
	cases := []struct {
		name string
		gid  string
		want string
	}{
		{name: "a global id", gid: "gid://gitlab/Discussion/abc123", want: "abc123"},
		{name: "already hexadecimal", gid: "abc123", want: "abc123"},
		{name: "nothing after the slash", gid: "gid://gitlab/Discussion/", want: "gid://gitlab/Discussion/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := discussionHex(tc.gid); got != tc.want {
				t.Errorf("discussionHex(%q) = %q, want %q", tc.gid, got, tc.want)
			}
		})
	}
}
