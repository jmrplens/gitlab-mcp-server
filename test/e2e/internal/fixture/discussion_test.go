// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// discussion_test.go drives the discussion builders against the stub, and
// pins the refusal that matters: a discussion GitLab answered with no notes
// leaves a case addressing note zero, so the builder reports it rather than
// handing it back.

package fixture

import (
	"net/http"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestDiscussionWrappers_Opened_ReturnTheThreadFromOneCreate drives the two
// exported builders against the stub: each sends the one create of its kind
// and returns the thread and its first note, with the commit beside for the
// commit kind.
func TestDiscussionWrappers_Opened_ReturnTheThreadFromOneCreate(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name string
		path string
		run  func(e *harness.Env) Discussion
		want Discussion
	}{
		{
			name: "merge request", path: "/api/v4/projects/1/merge_requests/2/discussions",
			run:  func(e *harness.Env) Discussion { return NewMergeRequestDiscussion(e, Project{ID: 1}, 2) },
			want: Discussion{ID: "abc123", NoteID: 77},
		},
		{
			name: "commit", path: "/api/v4/projects/1/repository/commits/" + sha + "/discussions",
			run:  func(e *harness.Env) Discussion { return NewCommitDiscussion(e, Project{ID: 1}, sha) },
			want: Discussion{ID: "abc123", NoteID: 77, CommitSHA: sha},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, e := detachedStub(t)
			stub.answers(http.MethodPost, tc.path, stubCreated(map[string]any{
				"id": "abc123", "notes": []any{map[string]any{"id": 77, "body": discussionBody}},
			}))

			if got := tc.run(e); got != tc.want {
				t.Errorf("the %s builder = %+v, want %+v", tc.name, got, tc.want)
			}
			requireSent(t, stub, "POST "+tc.path)
		})
	}
}

// TestCreateMergeRequestDiscussion_Created_ReadsTheThreadAndItsFirstNote
// checks that both identifiers a case needs come out of one answer.
func TestCreateMergeRequestDiscussion_Created_ReadsTheThreadAndItsFirstNote(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPost, "/api/v4/projects/1/merge_requests/2/discussions", stubCreated(map[string]any{
		"id": "abc123", "individual_note": false,
		"notes": []any{map[string]any{"id": 77, "body": discussionBody}},
	}))

	got, err := createMergeRequestDiscussion(t.Context(), client, 1, 2)
	if err != nil {
		t.Fatalf("createMergeRequestDiscussion() error = %v, want nil", err)
	}
	want := Discussion{ID: "abc123", NoteID: 77}
	if got != want {
		t.Errorf("createMergeRequestDiscussion() = %+v, want %+v", got, want)
	}
}

// TestCreateCommitDiscussion_Created_CarriesTheCommitBeside checks the one
// way the commit half differs: a commit discussion is addressed by the commit
// as well, so the SHA travels with it.
func TestCreateCommitDiscussion_Created_CarriesTheCommitBeside(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPost, "/api/v4/projects/1/repository/commits/"+sha+"/discussions", stubCreated(map[string]any{
		"id": "def456", "notes": []any{map[string]any{"id": 88, "body": discussionBody}},
	}))

	got, err := createCommitDiscussion(t.Context(), client, 1, sha)
	if err != nil {
		t.Fatalf("createCommitDiscussion() error = %v, want nil", err)
	}
	want := Discussion{ID: "def456", NoteID: 88, CommitSHA: sha}
	if got != want {
		t.Errorf("createCommitDiscussion() = %+v, want %+v", got, want)
	}
}

// TestDiscussionOf_Notes_RefusesAThreadThatCarriesNone checks that an answer
// with no usable note is reported, naming the discussion, rather than handed
// back with a note ID of zero.
func TestDiscussionOf_Notes_RefusesAThreadThatCarriesNone(t *testing.T) {
	cases := []struct {
		name       string
		discussion *gl.Discussion
		wantErr    bool
	}{
		{name: "one note", discussion: &gl.Discussion{ID: "a", Notes: []*gl.Note{{ID: 1}}}},
		{name: "no notes", discussion: &gl.Discussion{ID: "b"}, wantErr: true},
		{name: "nil note", discussion: &gl.Discussion{ID: "c", Notes: []*gl.Note{nil}}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := discussionOf(tc.discussion, "")
			if (err != nil) != tc.wantErr {
				t.Fatalf("discussionOf() error = %v, wantErr = %t", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if got.NoteID == 0 {
				t.Error("discussionOf() returned note 0, which addresses nothing")
			}
		})
	}
}
