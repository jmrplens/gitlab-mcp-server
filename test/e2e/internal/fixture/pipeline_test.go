// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// pipeline_test.go drives the pipeline builders, the configuration commit
// they stand on, the pipeline and job waits and the runner lookup against the
// stub.

package fixture

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// shortPipelinePolls makes the pipeline wait poll quickly for one test; the
// production interval is sized for a real runner.
func shortPipelinePolls(t *testing.T) {
	t.Helper()
	saved := pipelinePollInterval
	pipelinePollInterval = 10 * time.Millisecond
	t.Cleanup(func() { pipelinePollInterval = saved })
}

// shortPipelineWait gives the pipeline wait's default budget the bound a test
// needs, polling as fast as shortPipelinePolls does, and restores both
// afterwards. A test that drives a builder through NewPipeline sets one, so a
// defect that keeps the wait from ending fails the test at that bound rather
// than holding it for the fifteen minutes a runner is given.
func shortPipelineWait(t *testing.T, wait time.Duration) {
	t.Helper()
	shortPipelinePolls(t)
	saved := pipelineWait
	pipelineWait = wait
	t.Cleanup(func() { pipelineWait = saved })
}

// TestWaitForPipelineStatus_Running_ReturnsTheTerminalStatus checks that the
// wait polls through a running pipeline to its terminal status and tolerates
// a burst of API errors on the way.
func TestWaitForPipelineStatus_Running_ReturnsTheTerminalStatus(t *testing.T) {
	shortPipelinePolls(t)
	stub, client := newStubGitLab(t)
	stub.configure(func() {
		stub.pipelineFailures = 2
		stub.pipelineStatuses = []string{"pending", "running", "success"}
	})

	status, err := waitForPipelineStatus(context.Background(), client, 1, 10, 30*time.Second)
	if err != nil {
		t.Fatalf("waitForPipelineStatus() error = %v, want nil", err)
	}
	if status != "success" {
		t.Errorf("status = %q, want success", status)
	}
}

// TestWaitForPipelineStatus_NeverTerminal_FailsWithTheLastStatus checks the
// budget is enforced and the last status is named, which is the property the
// EE wait it replaces lacked.
func TestWaitForPipelineStatus_NeverTerminal_FailsWithTheLastStatus(t *testing.T) {
	shortPipelinePolls(t)
	stub, client := newStubGitLab(t)
	stub.configure(func() { stub.pipelineStatuses = []string{"pending"} })

	status, err := waitForPipelineStatus(context.Background(), client, 1, 10, 200*time.Millisecond)
	if !errors.Is(err, harness.ErrPollTimeout) {
		t.Fatalf("waitForPipelineStatus() error = %v, want a poll timeout", err)
	}
	if status != "pending" {
		t.Errorf("status = %q, want the last one seen", status)
	}
}

// TestWaitForPipelineStatus_ErrorsInARow_GivesUpAfterTen checks that a
// GitLab that stops answering ends the wait with the error rather than with
// the budget, naming how many polls failed.
func TestWaitForPipelineStatus_ErrorsInARow_GivesUpAfterTen(t *testing.T) {
	shortPipelinePolls(t)
	stub, client := newStubGitLab(t)
	stub.configure(func() { stub.pipelineFailures = pipelineMaxConsecutiveErrors + 5 })

	status, err := waitForPipelineStatus(context.Background(), client, 1, 10, 30*time.Second)
	if err == nil || errors.Is(err, harness.ErrPollTimeout) {
		t.Fatalf("waitForPipelineStatus() error = %v, want the API error after ten failures", err)
	}
	if status != "unknown" {
		t.Errorf("status = %q, want unknown when no poll ever answered", status)
	}
	var left int
	stub.configure(func() { left = stub.pipelineFailures })
	if left != 5 {
		t.Errorf("polls made = %d, want exactly %d", pipelineMaxConsecutiveErrors+5-left, pipelineMaxConsecutiveErrors)
	}
}

// TestIsTerminalPipelineStatus_Values_NamesTheFour pins the set a pipeline
// never leaves.
func TestIsTerminalPipelineStatus_Values_NamesTheFour(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{status: "success", want: true},
		{status: "failed", want: true},
		{status: "canceled", want: true},
		{status: "skipped", want: true},
		{status: "pending", want: false},
		{status: "running", want: false},
		{status: "created", want: false},
		{status: "", want: false},
	}
	for _, testCase := range cases {
		t.Run("status "+testCase.status, func(t *testing.T) {
			if got := IsTerminalPipelineStatus(testCase.status); got != testCase.want {
				t.Errorf("IsTerminalPipelineStatus(%q) = %t, want %t", testCase.status, got, testCase.want)
			}
		})
	}
}

// TestFindRunner_Description_ReturnsTheDockerRunner checks the lookup that
// replaces the two copies of findDockerRunnerID: the runner is found by the
// description the Docker orchestrator gives it, and its absence is reported
// with the count that was looked at.
func TestFindRunner_Description_ReturnsTheDockerRunner(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.configure(func() {
		stub.runners = []*gl.Runner{
			{ID: 11, Description: "somebody-else"},
			{ID: 12, Description: DockerRunnerDescription},
		}
	})

	id, seen, err := findRunner(context.Background(), client, DockerRunnerDescription)
	if err != nil {
		t.Fatalf("findRunner() error = %v, want nil", err)
	}
	if id != 12 || seen != 2 {
		t.Errorf("findRunner() = (%d, %d), want (12, 2)", id, seen)
	}

	id, seen, err = findRunner(context.Background(), client, "not-registered")
	if err != nil || id != 0 || seen != 2 {
		t.Errorf("findRunner(absent) = (%d, %d, %v), want (0, 2, nil)", id, seen, err)
	}
}

// TestDockerRunnerID_Detached_FindsTheStacksRunner checks the lookup the
// runner actions stand on whole: the runner the orchestrator described is
// handed back by its ID, whatever else the listing holds.
func TestDockerRunnerID_Detached_FindsTheStacksRunner(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() {
		stub.runners = []*gl.Runner{
			{ID: 11, Description: "somebody-else"},
			{ID: 12, Description: DockerRunnerDescription},
		}
	})

	if got := DockerRunnerID(e); got != 12 {
		t.Errorf("DockerRunnerID() = %d, want the runner described %q, 12", got, DockerRunnerDescription)
	}
}

// TestCIYAML_Shape_RunsOnAnyRunner pins the two properties the pipeline
// fixture relies on: one stage with one job, and no runner tags, so it is
// picked up by whatever runner the instance has.
func TestCIYAML_Shape_RunsOnAnyRunner(t *testing.T) {
	want := "stages:\n  - test\n\nfast-pass:\n  stage: test\n  script:\n    - echo \"e2e pipeline job\"\n  tags: []\n"
	if CIYAML != want {
		t.Errorf("CIYAML = %q, want %q", CIYAML, want)
	}
	if CIFilePath != ".gitlab-ci.yml" {
		t.Errorf("CIFilePath = %q, want .gitlab-ci.yml", CIFilePath)
	}
}

// TestManualJobCIYAML_Shape_DeclaresAPlayableJobInTheFirstStage pins the two
// properties the world whose case plays a job rests on: the job is manual,
// and it is in the same stage as the fast one. A manual job in a later stage
// is "created" until GitLab reaches that stage, and playing one in that state
// is the refusal this configuration exists to end.
func TestManualJobCIYAML_Shape_DeclaresAPlayableJobInTheFirstStage(t *testing.T) {
	if !strings.Contains(ManualJobCIYAML, ManualJobName+":\n  stage: test\n  when: manual\n") {
		t.Errorf("ManualJobCIYAML declares no manual job named %q in the first stage:\n%s", ManualJobName, ManualJobCIYAML)
	}
	if strings.Count(ManualJobCIYAML, "stage: test") != 2 {
		t.Errorf("ManualJobCIYAML does not keep both jobs in one stage:\n%s", ManualJobCIYAML)
	}
	if !strings.Contains(ManualJobCIYAML, "tags: []") {
		t.Error("ManualJobCIYAML declares runner tags, so the instance's runner would not pick its jobs up")
	}
	if strings.Contains(CIYAML, "when: manual") {
		t.Error("CIYAML declares a manual job, which would leave every pipeline world blocked")
	}
}

// TestFindPipelineJob_Answers covers what the job wait distinguishes: the job
// it was looking for, a listing that does not hold it yet, and a refusal.
func TestFindPipelineJob_Answers(t *testing.T) {
	manual := func(job *gl.Job) bool { return job.Name == ManualJobName }
	anyJob := func(*gl.Job) bool { return true }

	cases := []struct {
		name      string
		answer    scriptedAnswer
		accept    func(*gl.Job) bool
		want      int64
		wantState string
		wantErr   bool
	}{
		{
			name: "the manual job",
			answer: stubOK([]map[string]any{
				{"id": 10, "name": "fast-pass", "status": "success"},
				{"id": 11, "name": ManualJobName, "status": "manual"},
			}),
			accept: manual, want: 11,
		},
		{
			name:      "no manual job yet",
			answer:    stubOK([]map[string]any{{"id": 10, "name": "fast-pass", "status": "running"}}),
			accept:    manual,
			wantState: "fast-pass=running",
		},
		{
			name:      "no job at all",
			answer:    stubOK([]map[string]any{}),
			accept:    anyJob,
			wantState: "holds 0 job(s)",
		},
		{
			name:   "the first job",
			answer: stubOK([]map[string]any{{"id": 10, "name": "fast-pass", "status": "running"}}),
			accept: anyJob, want: 10,
		},
		{
			name:   "past a null row",
			answer: stubOK([]any{nil, map[string]any{"id": 10, "name": "fast-pass", "status": "running"}}),
			accept: anyJob, want: 10,
		},
		{
			name:    "refused",
			answer:  stubRefusal(http.StatusForbidden, "403 Forbidden"),
			accept:  anyJob,
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, client := newStubGitLab(t)
			stub.answers(http.MethodGet, "/api/v4/projects/2/pipelines/5/jobs", tc.answer)

			got, state, err := findPipelineJob(t.Context(), client, 2, 5, tc.accept)
			if (err != nil) != tc.wantErr {
				t.Fatalf("findPipelineJob() error = %v, wantErr = %t", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("findPipelineJob() = %d, want %d", got, tc.want)
			}
			if tc.wantState != "" && !strings.Contains(state, tc.wantState) {
				t.Errorf("findPipelineJob() state = %q, want it to mention %q", state, tc.wantState)
			}
		})
	}
}

// TestCreatePipeline_Answers_ReadsThePipelineAsCreated checks the creator
// asks for a pipeline on the ref it was given and hands it back in the status
// GitLab created it in, without waiting; a refusal comes back as it came.
func TestCreatePipeline_Answers_ReadsThePipelineAsCreated(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPost, "/api/v4/projects/2/pipeline",
		stubCreated(map[string]any{"id": 77, "ref": "main", "sha": "abc", "status": "created"}),
		stubRefusal(http.StatusBadRequest, "Pipeline filtered out by workflow rules."))

	got, err := createPipeline(t.Context(), client, 2, "main")
	if err != nil {
		t.Fatalf("createPipeline() error = %v, want nil", err)
	}
	if want := (Pipeline{ID: 77, Ref: "main", SHA: "abc", Status: "created"}); got != want {
		t.Errorf("createPipeline() = %+v, want %+v", got, want)
	}
	if sent := stub.recordedRequests()[0].Body["ref"]; sent != "main" {
		t.Errorf("createPipeline() sent ref %v, want main", sent)
	}

	got, err = createPipeline(t.Context(), client, 2, "main")
	if !IsStatus(err, http.StatusBadRequest) || got != (Pipeline{}) {
		t.Errorf("createPipeline() on a refusal = %+v, %v; want nothing and GitLab's 400", got, err)
	}
}

// TestCancelPipeline_Answers_NamesThePipelineItCouldNotCancel checks the
// cancel reaches the pipeline's cancel endpoint, and that a refusal names the
// pipeline and keeps GitLab's status.
func TestCancelPipeline_Answers_NamesThePipelineItCouldNotCancel(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodPost, "/api/v4/projects/2/pipelines/77/cancel",
		stubOK(map[string]any{"id": 77, "status": "canceling"}),
		stubRefusal(http.StatusForbidden, "403 Forbidden"))

	if err := cancelPipeline(t.Context(), client, 2, 77); err != nil {
		t.Fatalf("cancelPipeline() error = %v, want nil", err)
	}
	err := cancelPipeline(t.Context(), client, 2, 77)
	if !IsStatus(err, http.StatusForbidden) || !strings.Contains(err.Error(), "canceling pipeline 77 of project 2") {
		t.Errorf("cancelPipeline() on a refusal = %v, want GitLab's 403 naming the pipeline", err)
	}
}

// TestAwaitPipelineJob_Answers_WaitsForTheJobItWants covers the three endings
// of the job wait: the job appears after a listing that did not hold it yet,
// the budget runs out, and GitLab refuses the listing, which ends the wait at
// once rather than at the budget.
func TestAwaitPipelineJob_Answers_WaitsForTheJobItWants(t *testing.T) {
	manual := func(job *gl.Job) bool { return job.Name == ManualJobName }
	notYet := stubOK([]map[string]any{{"id": 10, "name": "fast-pass", "status": "running"}})
	cases := []struct {
		name    string
		answers []scriptedAnswer
		wait    time.Duration
		want    int64
		wantErr error
		refused bool
	}{
		{
			name:    "appears on the second listing",
			answers: []scriptedAnswer{notYet, stubOK([]map[string]any{{"id": 11, "name": ManualJobName, "status": "manual"}})},
			wait:    30 * time.Second, want: 11,
		},
		{name: "never appears", answers: []scriptedAnswer{notYet}, wait: 100 * time.Millisecond, wantErr: harness.ErrPollTimeout},
		{name: "listing refused", answers: []scriptedAnswer{stubRefusal(http.StatusForbidden, "403 Forbidden")}, wait: 30 * time.Second, refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, client := newStubGitLab(t)
			stub.answers(http.MethodGet, "/api/v4/projects/2/pipelines/5/jobs", tc.answers...)

			started := time.Now()
			got, err := awaitPipelineJob(t.Context(), client, 2, 5, tc.wait, manual)
			if got != tc.want {
				t.Errorf("awaitPipelineJob() = %d, want %d", got, tc.want)
			}
			switch {
			case tc.refused:
				if !IsStatus(err, http.StatusForbidden) || time.Since(started) > 10*time.Second {
					t.Errorf("awaitPipelineJob() on a refused listing = %v after %s, want GitLab's 403 at once", err, time.Since(started))
				}
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("awaitPipelineJob() error = %v, want %v", err, tc.wantErr)
				}
			case err != nil:
				t.Errorf("awaitPipelineJob() error = %v, want nil", err)
			}
		})
	}
}

// oneRunner is the instance runner listing of a run that has one, which is
// what the pipeline builder asks before it creates anything.
var oneRunner = stubOK([]map[string]any{{"id": 1, "description": DockerRunnerDescription}})

// gitLabSkipCIPattern is how GitLab reads a commit message as asking it not
// to run the pipeline of the push the commit arrives on: SKIP_PATTERN in
// lib/gitlab/ci/pipeline/chain/skip.rb, matched without regard to case. The
// tests hold a message to GitLab's own reading rather than to one spelling,
// since the reading is what decides whether the push's pipeline runs.
var gitLabSkipCIPattern = regexp.MustCompile(`(?i)\[(ci[ _-]skip|skip[ _-]ci)\]`)

// sentCICommit is the one commit a builder sent that writes the pipeline
// configuration, as the commits endpoint received it.
type sentCICommit struct {
	branch  string
	message string
	content string
}

// ciCommitTo returns the commit a builder sent to the project that writes the
// pipeline configuration, failing the test unless it sent exactly one.
func ciCommitTo(t *testing.T, stub *stubGitLab, projectID int64) sentCICommit {
	t.Helper()

	path := "/api/v4/projects/" + strconv.FormatInt(projectID, 10) + "/repository/commits"
	var found []sentCICommit
	for _, request := range stub.recordedRequests() {
		if request.Method != http.MethodPost || request.Path != path {
			continue
		}
		actions, _ := request.Body["actions"].([]any)
		for _, raw := range actions {
			action, _ := raw.(map[string]any)
			if action["file_path"] != CIFilePath {
				continue
			}
			branch, _ := request.Body["branch"].(string)
			message, _ := request.Body["commit_message"].(string)
			content, _ := action["content"].(string)
			found = append(found, sentCICommit{branch: branch, message: message, content: content})
		}
	}
	if len(found) != 1 {
		t.Fatalf("the builder sent %d commit(s) of %s to project %d, want one; sent: %v", len(found), CIFilePath, projectID, sentPaths(stub))
	}
	return found[0]
}

// assertSkipsThePushPipeline holds a configuration commit to the rule every
// one a pipeline of the builder's own follows keeps: it lands on the default
// branch with a message GitLab reads as skipping the push's pipeline, so the
// pipeline the builder creates next is the only one that runs.
func assertSkipsThePushPipeline(t *testing.T, commit sentCICommit, wantBranch, wantContent string) {
	t.Helper()
	if commit.branch != wantBranch {
		t.Errorf("the configuration was committed to %q, want the default branch %q", commit.branch, wantBranch)
	}
	if commit.content != wantContent {
		t.Errorf("the configuration committed is\n%s\nwant\n%s", commit.content, wantContent)
	}
	if !gitLabSkipCIPattern.MatchString(commit.message) {
		t.Errorf("the configuration was committed as %q, which GitLab does not read as skipping the push's pipeline, "+
			"so the push runs every job once more beside the pipeline the builder creates", commit.message)
	}
}

// TestSkipCIMarker_Spelling_IsReadByGitLabAsSkippingThePush pins the marker
// to GitLab's own reading of a commit message, alone and in the middle of one,
// since a spelling GitLab does not recognize skips nothing and fails nothing.
func TestSkipCIMarker_Spelling_IsReadByGitLabAsSkippingThePush(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{name: "alone", message: SkipCIMarker},
		{name: "in a subject with a body", message: "ci: add a configuration " + SkipCIMarker + "\n\nWith a body."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !gitLabSkipCIPattern.MatchString(tc.message) {
				t.Errorf("GitLab does not read %q as skipping the push's pipeline", tc.message)
			}
		})
	}
}

// TestCIFile_Detached_CommitsWithoutAPushPipeline checks the configuration
// commit the pipeline scenarios stand on: CIYAML on the default branch, with
// a message that keeps the push from running a pipeline beside the one each
// scenario creates through the API.
func TestCIFile_Detached_CommitsWithoutAPushPipeline(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodPost, "/api/v4/projects/2/repository/commits", stubCreated(map[string]any{"id": "ci-sha", "short_id": "ci-sha"}))

	got := CIFile(e, Project{ID: 2, DefaultBranch: "trunk"})

	if want := (Commit{SHA: "ci-sha", ShortID: "ci-sha", Branch: "trunk", FilePath: CIFilePath}); got != want {
		t.Errorf("CIFile() = %+v, want %+v", got, want)
	}
	assertSkipsThePushPipeline(t, ciCommitTo(t, stub, 2), "trunk", CIYAML)
}

// TestNewPipeline_Detached_CreatesOnTheRefAndWaitsForItToFinish checks the
// pipeline builder whole on a run with a runner: the pipeline asked for on
// the ref it was given, and handed back once it reached a terminal status,
// carrying that status rather than the one it was created in.
func TestNewPipeline_Detached_CreatesOnTheRefAndWaitsForItToFinish(t *testing.T) {
	shortPipelineWait(t, 10*time.Second)
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/runners", oneRunner)
	stub.answers(http.MethodPost, "/api/v4/projects/2/pipeline", stubCreated(map[string]any{"id": 77, "ref": "trunk", "sha": "abc", "status": "created"}))
	stub.configure(func() { stub.pipelineStatuses = []string{"running", "success"} })

	got := NewPipeline(e, Project{ID: 2}, "trunk")

	if want := (Pipeline{ID: 77, Ref: "trunk", SHA: "abc", Status: "success"}); got != want {
		t.Errorf("NewPipeline() = %+v, want %+v", got, want)
	}
	if sent := requestTo(t, stub, http.MethodPost, "/api/v4/projects/2/pipeline").Body["ref"]; sent != "trunk" {
		t.Errorf("NewPipeline() asked for a pipeline on %v, want trunk", sent)
	}
}

// TestWaitForPipeline_ZeroTimeout_TakesTheDefaultBudget checks the wait a
// scenario calls with no budget of its own, which is how the pipeline
// creation scenario reads the pipeline the server created: it waits on the
// default budget and hands back the terminal status. That the budget is the
// default one shows where it runs out, in the fatal case "pipeline default
// wait".
func TestWaitForPipeline_ZeroTimeout_TakesTheDefaultBudget(t *testing.T) {
	shortPipelineWait(t, 10*time.Second)
	stub, e := detachedStub(t)
	stub.configure(func() { stub.pipelineStatuses = []string{"running", "failed"} })

	if got := WaitForPipeline(e, Project{ID: 2}, 77, 0); got != "failed" {
		t.Errorf("WaitForPipeline() = %q, want the terminal status failed", got)
	}
}

// TestNewPipeline_NoRunner_SkipsBeforeCreatingAnything checks the pipeline
// builder on a run without a runner: its test is skipped, and no pipeline is
// asked for, since nothing would ever run one.
func TestNewPipeline_NoRunner_SkipsBeforeCreatingAnything(t *testing.T) {
	stub, client := newStubGitLab(t)
	stub.answers(http.MethodGet, "/api/v4/runners", stubOK([]map[string]any{}))
	var skipped *testing.T
	returned := false

	t.Run("no runner", func(t *testing.T) {
		skipped = t
		NewPipeline(harness.NewDetached(t, client), Project{ID: 2}, "trunk")
		returned = true
	})

	if !skipped.Skipped() || returned {
		t.Errorf("the test was skipped = %t and the builder returned = %t, want it skipped before returning", skipped.Skipped(), returned)
	}
	if sent := sentPaths(stub); !slices.Equal(sent, []string{"GET /api/v4/runners"}) {
		t.Errorf("the builder asked for %v, want the runner listing and nothing after it", sent)
	}
}

// TestNewPipelineNoWait_Detached_HandsItBackAsCreated checks the builder that
// does not wait: the pipeline is asked for on the ref it was given and handed
// back in the status GitLab created it in, without asking whether a runner is
// there or how the pipeline went.
func TestNewPipelineNoWait_Detached_HandsItBackAsCreated(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodPost, "/api/v4/projects/2/pipeline", stubCreated(map[string]any{"id": 78, "ref": "trunk", "sha": "abc", "status": "created"}))

	got := NewPipelineNoWait(e, Project{ID: 2}, "trunk")

	if want := (Pipeline{ID: 78, Ref: "trunk", SHA: "abc", Status: "created"}); got != want {
		t.Errorf("NewPipelineNoWait() = %+v, want %+v", got, want)
	}
	if sent := sentPaths(stub); !slices.Equal(sent, []string{"POST /api/v4/projects/2/pipeline"}) {
		t.Errorf("the builder asked for %v, want the pipeline and nothing else", sent)
	}
}

// TestPipelineJobID_Detached_FindsTheJobEachCallerWants checks the two job
// lookups whole: the first job of the listing, and the manual one wherever it
// sits in it.
func TestPipelineJobID_Detached_FindsTheJobEachCallerWants(t *testing.T) {
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/projects/2/pipelines/77/jobs", stubOK([]map[string]any{
		{"id": 87, "name": "build", "status": "pending"},
		{"id": 88, "name": ManualJobName, "status": "manual"},
	}))

	if got := FirstPipelineJobID(e, Project{ID: 2}, 77); got != 87 {
		t.Errorf("FirstPipelineJobID() = %d, want the first job, 87", got)
	}
	if got := ManualPipelineJobID(e, Project{ID: 2}, 77); got != 88 {
		t.Errorf("ManualPipelineJobID() = %d, want the manual job, 88", got)
	}
}

// pipelineConfigurations is every pipeline configuration a builder of this
// package commits, by the name it is declared under.
var pipelineConfigurations = map[string]string{
	"CIYAML":             CIYAML,
	"ManualJobCIYAML":    ManualJobCIYAML,
	"FailingCIYAML":      FailingCIYAML,
	"worldCIYAML":        worldCIYAML,
	"sastReportPipeline": sastReportPipeline,
}

// pipelineKeywords are the top-level keys of a configuration that are not
// jobs, so carry no script.
var pipelineKeywords = []string{"stages", "variables", "workflow", "default", "include"}

// TestPipelineConfigurations_EveryJobScript_IsAListOfStrings parses every
// configuration the builders commit the way GitLab reads it, as YAML, and
// holds each job's script to what GitLab accepts: a list whose every entry is
// a string. A shell line written as a plain YAML scalar with a colon and a
// space inside it reads as a mapping, quoted words or not, and GitLab refuses
// the pipeline with "script config should be a string or a nested array of
// strings up to 10 levels deep"; FailingCIYAML carried one until 2026-11-01,
// and every failed job world of the model evaluation stopped on it.
func TestPipelineConfigurations_EveryJobScript_IsAListOfStrings(t *testing.T) {
	for name, configuration := range pipelineConfigurations {
		t.Run(name, func(t *testing.T) {
			var parsed map[string]any
			if err := yaml.Unmarshal([]byte(configuration), &parsed); err != nil {
				t.Fatalf("the configuration does not parse as YAML: %v", err)
			}
			jobs := 0
			for key, value := range parsed {
				if slices.Contains(pipelineKeywords, key) {
					continue
				}
				jobs++
				checkJobScript(t, key, value)
			}
			if jobs == 0 {
				t.Errorf("the configuration declares no job")
			}
		})
	}
}

// checkJobScript holds one job's script to a list of strings.
func checkJobScript(t *testing.T, job string, value any) {
	t.Helper()
	definition, isMap := value.(map[string]any)
	if !isMap {
		t.Errorf("job %s is a %T, not a mapping", job, value)
		return
	}
	script, isList := definition["script"].([]any)
	if !isList || len(script) == 0 {
		t.Errorf("job %s has script %#v, want a list of shell lines", job, definition["script"])
		return
	}
	for index, line := range script {
		if _, isString := line.(string); !isString {
			t.Errorf("job %s: script line %d reads as a %T, %#v, which GitLab refuses; quote the whole line", job, index+1, line, line)
		}
	}
}

// TestJobDescription_NamesWhatTheWaitWantedOrSaysAnyJob covers both halves of
// the message a job wait fails with.
func TestJobDescription_NamesWhatTheWaitWantedOrSaysAnyJob(t *testing.T) {
	if got := jobDescription(""); got != "at all" {
		t.Errorf("jobDescription(%q) = %q, want %q", "", got, "at all")
	}
	if got := jobDescription("named deploy"); got != "named deploy" {
		t.Errorf("jobDescription() = %q, want the description it was given", got)
	}
}
