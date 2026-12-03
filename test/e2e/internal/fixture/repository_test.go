// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// repository_test.go pins the commit retry rules and the content helpers.

package fixture

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/png"
	"net/http"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// The commit and file routes the repository builders' tests script.
const (
	commitsPath = "/api/v4/projects/2/repository/commits"
	readmePath  = "/api/v4/projects/2/repository/files/README.md"
)

// fileAnswer is a file read GitLab answers with the given content, last
// committed in the given commit.
func fileAnswer(content, lastCommit string) scriptedAnswer {
	return stubOK(map[string]any{
		"file_path": "README.md", "content": base64.StdEncoding.EncodeToString([]byte(content)),
		"encoding": "base64", "last_commit_id": lastCommit,
	})
}

// TestCommitFile_Endings_CommitOnceOrSettleOnTheFileThere checks the four
// ways the file builder ends without failing: a file it creates, one already
// there with the content asked for, one there with other content it updates,
// and one GitLab says the update would not change.
func TestCommitFile_Endings_CommitOnceOrSettleOnTheFileThere(t *testing.T) {
	exists := stubRefusal(http.StatusBadRequest, "A file with this name already exists")
	created := stubCreated(map[string]any{"id": "0123456789abcdef", "short_id": "01234567"})
	cases := []struct {
		name    string
		commits []scriptedAnswer
		file    scriptedAnswer
		want    Commit
		sent    []string
	}{
		{
			name: "created", commits: []scriptedAnswer{created},
			want: Commit{SHA: "0123456789abcdef", ShortID: "01234567", Branch: "feature", FilePath: "README.md"},
			sent: []string{"POST " + commitsPath},
		},
		{
			name: "already there", commits: []scriptedAnswer{exists}, file: fileAnswer("hello\n", "fedcba9876543210"),
			want: Commit{SHA: "fedcba9876543210", ShortID: "fedcba98", Branch: "feature", FilePath: "README.md"},
			sent: []string{"POST " + commitsPath, "GET " + readmePath},
		},
		{
			name: "updated", commits: []scriptedAnswer{exists, created}, file: fileAnswer("other\n", "fedcba9876543210"),
			want: Commit{SHA: "0123456789abcdef", ShortID: "01234567", Branch: "feature", FilePath: "README.md"},
			sent: []string{"POST " + commitsPath, "GET " + readmePath, "POST " + commitsPath},
		},
		{
			name:    "unchanged",
			commits: []scriptedAnswer{exists, stubRefusal(http.StatusBadRequest, "A file with this name has not been changed")},
			file:    fileAnswer("other\n", "fedcba9876543210"),
			want:    Commit{SHA: "fedcba9876543210", ShortID: "fedcba98", Branch: "feature", FilePath: "README.md"},
			sent:    []string{"POST " + commitsPath, "GET " + readmePath, "POST " + commitsPath},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, e := detachedStub(t)
			stub.answers(http.MethodPost, commitsPath, tc.commits...)
			if tc.file.status != 0 {
				stub.answers(http.MethodGet, readmePath, tc.file)
			}

			got := CommitFile(e, Project{ID: 2, DefaultBranch: "main"}, "feature", "README.md", "hello\n", "add the readme")

			if got != tc.want {
				t.Errorf("CommitFile() = %+v, want %+v", got, tc.want)
			}
			requireSent(t, stub, tc.sent...)
		})
	}
}

// TestNewBranch_Created_BranchesFromTheDefaultBranch drives the branch
// builder against the stub: one create from the project's default branch,
// and the branch with the commit it points at.
func TestNewBranch_Created_BranchesFromTheDefaultBranch(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodPost, "/api/v4/projects/2/repository/branches", stubCreated(map[string]any{
		"name": "feature", "commit": map[string]any{"id": "abc123"},
	}))

	got := NewBranch(e, Project{ID: 2, DefaultBranch: "trunk"}, "feature")

	if got != (Branch{Name: "feature", SHA: "abc123"}) {
		t.Errorf("NewBranch() = %+v, want feature at abc123", got)
	}
	if body := stub.recordedRequests()[0].Body; body["ref"] != "trunk" {
		t.Errorf("the branch was cut from %v, want the default branch", body["ref"])
	}
}

// TestPNGBase64_Encoded_DecodesToTheFixtureImage checks the encoded image a
// case uploads is the PNG the library generates.
func TestPNGBase64_Encoded_DecodesToTheFixtureImage(t *testing.T) {
	decoded, err := base64.StdEncoding.DecodeString(PNGBase64(settingsEnv(t, nil)))
	if err != nil {
		t.Fatalf("PNGBase64() is not base64: %v", err)
	}
	want, err := PNG()
	if err != nil {
		t.Fatalf("PNG() error = %v", err)
	}
	if !bytes.Equal(decoded, want) {
		t.Error("PNGBase64() decodes to something other than the fixture image")
	}
}

// TestCommitRetryable_BranchNotReady_NamesAStartBranchThenDropsIt walks the
// two-step dance a commit on a fresh branch goes through: the first refusal
// turns the start branch on, the "already exists" that follows turns it off,
// and a file that already exists with the start branch off is not retried at
// all, since that is the create-or-update fallback's signal.
func TestCommitRetryable_BranchNotReady_NamesAStartBranchThenDropsIt(t *testing.T) {
	needStartBranch := false

	if !commitRetryable(errors.New("you can only create or edit files when you are on a branch"), &needStartBranch) || !needStartBranch {
		t.Fatalf("the branch-not-ready refusal should be retried with a start branch; need=%t", needStartBranch)
	}
	if !commitRetryable(errors.New("a branch with this name already exists"), &needStartBranch) || needStartBranch {
		t.Fatalf("the branch-exists answer should be retried without the start branch; need=%t", needStartBranch)
	}
	if commitRetryable(errors.New("a file with this name already exists"), &needStartBranch) {
		t.Fatal("a file that already exists is the fallback's signal, not a retry")
	}
	if !commitRetryable(errors.New("connection reset by peer"), &needStartBranch) {
		t.Fatal("a transient network error is retried")
	}
	if commitRetryable(errors.New("403 Forbidden"), &needStartBranch) {
		t.Fatal("a refusal is not retried")
	}
}

// TestCommitRetryReason_ByClass_NamesTheStep checks the log line each retry
// carries.
func TestCommitRetryReason_ByClass_NamesTheStep(t *testing.T) {
	cases := []struct {
		name            string
		err             error
		needStartBranch bool
		want            string
	}{
		{name: "not ready", err: errors.New("only create or edit files when you are on a branch"), want: "branch not ready, naming a start branch"},
		{name: "exists with start branch", err: errors.New("already exists"), needStartBranch: true, want: "branch exists now, dropping the start branch"},
		{name: "network", err: errors.New("EOF"), want: "transient network error"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := commitRetryReason(testCase.err, testCase.needStartBranch); got != testCase.want {
				t.Errorf("commitRetryReason() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// branchRefusedThroughTheServer is the branch refusal as a scenario reads it
// off a tool error, the server's words around GitLab's.
const branchRefusedThroughTheServer = "tool_error after 41ms: repository.commit_create: You can only create or edit files when you are on a branch"

// TestRetryWhileBranchSettles_RetriesOnlyTheBranchRefusal checks what a
// scenario's write to a branch it has just created through the server is tried
// again for: the branch refusal, as the tool error carries it, until the write
// goes through, and nothing else, so a refusal of another kind comes back after
// the one attempt that met it.
func TestRetryWhileBranchSettles_RetriesOnlyTheBranchRefusal(t *testing.T) {
	cases := []struct {
		name      string
		answers   []error
		wantCalls int
		wantErr   string
	}{
		{name: "refused once, then written", answers: []error{errors.New(branchRefusedThroughTheServer), nil}, wantCalls: 2},
		{name: "written at once", answers: []error{nil}, wantCalls: 1},
		{
			name:      "another refusal is not retried",
			answers:   []error{errors.New("tool_error after 9ms: repository.commit_create: A file with this name already exists")},
			wantCalls: 1, wantErr: "A file with this name already exists",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, e := detachedStub(t)
			calls := 0
			got, err := RetryWhileBranchSettles(e, "commit create on feature", func() (string, error) {
				answer := testCase.answers[calls]
				calls++
				if answer != nil {
					return "", answer
				}
				return "written", nil
			})
			if calls != testCase.wantCalls {
				t.Errorf("the write was sent %d times, want %d", calls, testCase.wantCalls)
			}
			switch {
			case testCase.wantErr == "" && (err != nil || got != "written"):
				t.Errorf("RetryWhileBranchSettles() = %q, %v; want the write's answer", got, err)
			case testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)):
				t.Errorf("RetryWhileBranchSettles() error = %v, want the refusal %q", err, testCase.wantErr)
			}
		})
	}
}

// TestShortSHA_Lengths_AbbreviatesLikeGitLab checks the eight-character
// short id and that a short input is left alone.
func TestShortSHA_Lengths_AbbreviatesLikeGitLab(t *testing.T) {
	cases := []struct {
		sha  string
		want string
	}{
		{sha: "0123456789abcdef0123456789abcdef01234567", want: "01234567"},
		{sha: "abc", want: "abc"},
		{sha: "", want: ""},
	}
	for _, testCase := range cases {
		t.Run("sha "+testCase.sha, func(t *testing.T) {
			if got := ShortSHA(testCase.sha); got != testCase.want {
				t.Errorf("ShortSHA(%q) = %q, want %q", testCase.sha, got, testCase.want)
			}
		})
	}
}

// TestPNG_Encoded_DecodesAsAOneByOneImage checks the bytes are a PNG of the
// promised size, since GitLab validates an avatar before storing it.
func TestPNG_Encoded_DecodesAsAOneByOneImage(t *testing.T) {
	data, err := PNG()
	if err != nil {
		t.Fatalf("PNG() error = %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the bytes do not decode as a PNG: %v", err)
	}
	if bounds := decoded.Bounds(); bounds.Dx() != 1 || bounds.Dy() != 1 {
		t.Errorf("image is %dx%d, want 1x1", bounds.Dx(), bounds.Dy())
	}
}

// TestBranchOf_Commit_ReadsTheSHAThroughThePointer checks the one field a
// branch is read through a pointer for.
func TestBranchOf_Commit_ReadsTheSHAThroughThePointer(t *testing.T) {
	got := branchOf(&gl.Branch{Name: "feature", Commit: &gl.Commit{ID: "abc"}})
	if got != (Branch{Name: "feature", SHA: "abc"}) {
		t.Errorf("branchOf() = %+v, want feature at abc", got)
	}
	if bare := branchOf(&gl.Branch{Name: "bare"}); bare.SHA != "" {
		t.Errorf("branchOf(no commit).SHA = %q, want empty", bare.SHA)
	}
}
