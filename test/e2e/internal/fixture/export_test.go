// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// export_test.go hands the stub GitLab to the external test package of this
// directory, fixture_test, under exported names.
//
// The model evaluation's worlds (test/e2e/modeleval/worlds.go) are built out
// of this package's builders, so the stub their requests are scripted against
// is this one. It lives in a test file, and a test of this package cannot
// import the model evaluation, which imports this package: the cycle is only
// broken by an external test package, and that package sees nothing
// unexported. These names are compiled only into this directory's test binary,
// so neither the library nor the suites that import it carry them.

package fixture

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// StubGitLab is the stub, under a name the external test package can spell.
type StubGitLab = stubGitLab

// StubAnswer is one answer the stub was told to give.
type StubAnswer = scriptedAnswer

// StubRequest is a request the scripted route was sent.
type StubRequest = stubRequest

// NewStubEnv starts a stub and hands back a detached Env pointed at it that
// carries the given probe answers and settings, for a test that drives a
// builder whole.
func NewStubEnv(t *testing.T, runtime harness.Runtime, settings map[string]string) (*StubGitLab, *harness.Env) {
	t.Helper()
	stub, client := newStubGitLab(t)
	return stub, harness.NewDetachedWith(t, client, harness.Detached{Runtime: runtime, Settings: settings})
}

// StubOK is an answer of 200 carrying body.
func StubOK(body any) StubAnswer { return stubOK(body) }

// StubCreated is an answer of 201 carrying body.
func StubCreated(body any) StubAnswer { return stubCreated(body) }

// StubNoContent is an answer of 204, what a deletion is answered with.
func StubNoContent() StubAnswer { return stubNoContent() }

// StubRefusal is GitLab refusing with status and message.
func StubRefusal(status int, message string) StubAnswer {
	return stubRefusal(status, message)
}

// Answers scripts what one method and path is answered with.
func (s *stubGitLab) Answers(method, path string, answers ...StubAnswer) {
	s.answers(method, path, answers...)
}

// AnswersUnder scripts what one method is answered with on every path under
// a prefix.
func (s *stubGitLab) AnswersUnder(method, prefix string, answers ...StubAnswer) {
	s.answersUnder(method, prefix, answers...)
}

// AddProject registers a project the stub keeps in state, which is what
// answers its reads and its deletion.
func (s *stubGitLab) AddProject(id int64, name, path string) { s.addProject(id, name, path) }

// AddGroup registers a group the stub keeps in state, the same way.
func (s *stubGitLab) AddGroup(id int64, name, path string) { s.addGroup(id, name, path) }

// AddUser registers a user the stub keeps in state, the same way.
func (s *stubGitLab) AddUser(id int64, username string) { s.addUser(id, username) }

// ExpectDeletes names the deletions of objects kept in state the stub must
// have been asked for once the cleanups have run.
func (s *stubGitLab) ExpectDeletes(want ...string) { s.expectDeletes(want...) }

// Sent lists the method and path of every request the scripted route
// answered, in order.
func (s *stubGitLab) Sent() []string { return sentPaths(s) }

// Requests returns every request the scripted route answered, in order.
func (s *stubGitLab) Requests() []StubRequest { return s.recordedRequests() }

// SetState puts what a stateful read answers under its request path.
func (s *stubGitLab) SetState(path string, body any) {
	s.configure(func() { s.state[path] = body })
}

// Refuse makes the stub refuse every request to path with status, ahead of
// anything it would answer there.
func (s *stubGitLab) Refuse(path string, status int) {
	s.configure(func() {
		if s.refusals == nil {
			s.refusals = map[string]int{}
		}
		s.refusals[path] = status
	})
}

// SetMergeStatuses sets what successive reads of a merge request answer as
// its detailed merge status, the last repeating.
func (s *stubGitLab) SetMergeStatuses(statuses ...string) {
	s.configure(func() { s.mergeStatuses = slices.Clone(statuses) })
}

// SetPipelineStatuses sets what successive reads of a pipeline answer as its
// status, the last repeating.
func (s *stubGitLab) SetPipelineStatuses(statuses ...string) {
	s.configure(func() { s.pipelineStatuses = slices.Clone(statuses) })
}

// QueueGraphQL sets the raw bodies successive GraphQL documents are answered
// with, the last repeating.
func (s *stubGitLab) QueueGraphQL(bodies ...string) {
	s.configure(func() { s.graphqlAnswers = slices.Clone(bodies) })
}

// GraphQLDocuments returns every GraphQL document the stub was sent.
func (s *stubGitLab) GraphQLDocuments() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.graphqlDocuments)
}

// Deletes returns what the stub was asked to delete of the objects it keeps
// in state, in order.
func (s *stubGitLab) Deletes() []string { return s.recordedDeletes() }

// StateKeys lists the request paths a test put state under, for a message.
func (s *stubGitLab) StateKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.state))
}

// ScriptSharedWorld readies the stub for a build of the process's shared
// World: a World nothing has built yet for this test, put back when it ends,
// waits short enough for a test, and every request the build sends scripted.
func ScriptSharedWorld(t *testing.T, s *StubGitLab) {
	t.Helper()
	shortWorldPipelineWaits(t)
	unbuiltSharedWorld(t)
	scriptWorldBuild(s)
}

// ShortWaits bounds the waits a builder polls through, for a test that
// drives one whole: a defect that keeps a wait from ending fails the test at
// the bound rather than holding it for the budget a real GitLab is given.
func ShortWaits(t *testing.T) {
	t.Helper()
	shortPipelineWait(t, 10*time.Second)
	shortBranchListedPolls(t)
}

// OneRunner is the runner listing that lets a pipeline builder go on.
var OneRunner = oneRunner

// The GraphQL answers the epic builders' own tests script: an epic created
// as work item 77, a note on it, an issue read as work item 88, and that
// issue made the epic's child.
const (
	EpicCreated       = epicCreated
	EpicNoteCreated   = epicNoteCreated
	IssueAsWorkItem   = issueAsWorkItem
	EpicChildAssigned = epicChildAssigned
)

// ScriptMergeTrain scripts every request the merge train builder sends:
// group 30, project 31 in it with both train switches kept, and merge
// request 1 mergeable.
func ScriptMergeTrain(s *StubGitLab) {
	scriptMergeTrain(s, map[string]any{"merge_pipelines_enabled": true, "merge_trains_enabled": true})
}

// ScriptVulnerableProject readies the stub for the vulnerable project
// builder: project 2, its pipeline 77 succeeding as iid 7, GitLab's report
// holding every finding, and the waits and the exit sweep bounded to the
// test.
func ScriptVulnerableProject(t *testing.T, s *StubGitLab) {
	t.Helper()
	captureExitHooks(t)
	shortVulnerabilityReportWait(t, 10*time.Second)
	scriptVulnerableProject(s, "success", vulnerableReport)
}

// VulnerableProjectPath is where the vulnerable project builder makes its
// project.
const VulnerableProjectPath = vulnerableProjectPath
