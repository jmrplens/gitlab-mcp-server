// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// stubInstance answers what one run asks GitLab and the Bitbucket fixture,
// both from one handler. It answers every step with success unless told
// otherwise, and records the requests it was sent.
type stubInstance struct {
	// unready makes the readiness probe answer 503.
	unready atomic.Bool
	// licensePlan is the plan GET /api/v4/license reports, none when empty.
	licensePlan string
	// export is the usage export's body.
	export string
	// purlTypes is what the settings report for package_metadata_purl_types.
	purlTypes string

	mu       sync.Mutex
	requests []string
}

// seen returns the requests the stub was sent, as "METHOD path".
func (s *stubInstance) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// ServeHTTP answers one request.
func (s *stubInstance) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	route := r.Method + " " + r.URL.Path
	switch route {
	case "GET /-/readiness":
		if s.unready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	case "GET /api/v4/version":
		_, _ = w.Write([]byte(`{"version":"19.6.0","revision":"abc123"}`))
	case "POST /oauth/token":
		_, _ = w.Write([]byte(`{"access_token":"root-oauth"}`))
	case "PUT /api/v4/application/settings", "POST /api/graphql":
		_, _ = w.Write([]byte(`{}`))
	case "GET /api/v4/application/settings":
		purl := s.purlTypes
		if purl == "" {
			purl = "[]"
		}
		_, _ = w.Write([]byte(`{"package_metadata_purl_types":` + purl + `}`))
	case "POST /api/v4/users":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":7}`))
	case "POST /api/v4/users/7/personal_access_tokens":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"glpat-e2e"}`))
	case "POST /api/v4/user/runners":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"glrt-e2e"}`))
	case "GET /api/v4/license":
		if s.licensePlan == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"plan":"` + s.licensePlan + `"}`))
	case "POST /api/v4/license":
		s.licensePlan = "ultimate"
		w.WriteHeader(http.StatusCreated)
	case "GET /api/v4/license/usage_export.csv":
		_, _ = w.Write([]byte(s.export))
	case "GET /status":
		_, _ = w.Write([]byte(`{"state":"RUNNING"}`))
	case "POST /rest/api/1.0/projects", "POST /rest/api/1.0/projects/E2E/repos":
		w.WriteHeader(http.StatusCreated)
	case "PUT /rest/api/1.0/projects/E2E/repos/fixture/browse/README.md":
		w.WriteHeader(http.StatusOK)
	case "PUT /rest/access-tokens/1.0/users/admin":
		_, _ = w.Write([]byte(`{"token":"bbt-e2e"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// handlerTransport answers each request through a handler, with no listener
// between them, so a test of a wait can run in a synctest bubble, whose clock
// moves only while nothing waits on a socket.
type handlerTransport struct{ handler http.Handler }

// RoundTrip answers the request with what the handler writes, or with the
// context's end for a request whose time is up.
func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	return handlerAnswer(h.handler, r), nil
}

// handlerAnswer is what a handler answers one request with.
func handlerAnswer(handler http.Handler, r *http.Request) *http.Response {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, r)
	answer := recorder.Result()
	answer.Request = r
	return answer
}

// runFakes answers the programs a whole run starts: docker, git, go and
// gotestsum. Each gotestsum pass and each gate is recorded in events, in
// order, with the steps around them, and testsStatus and gateStatus are what
// the passes and the gates exit with.
type runFakes struct {
	mu          sync.Mutex
	events      []string
	testsStatus int
	gateStatus  int
	releaseGate int
	upStatus    int
	// registryDown gives every image a local copy that the registry cannot
	// be asked about, as on a host whose registry is blocked.
	registryDown bool
	// afterMainPass runs when the main pass ends.
	afterMainPass func()
}

// note records one event.
func (f *runFakes) note(event string) {
	f.mu.Lock()
	f.events = append(f.events, event)
	f.mu.Unlock()
}

// answer answers one program.
func (f *runFakes) answer(c command) fakeAnswer {
	line := commandLine(c)
	switch {
	case c.name == "git":
		return fakeAnswer{stdout: "0123456789abcdef\n"}
	case strings.Contains(line, " down -v --remove-orphans"):
		f.note("down")
	case strings.Contains(line, " up -d"):
		f.note("up")
		return fakeAnswer{status: f.upStatus}
	case strings.HasPrefix(line, "docker image inspect --format {{.Id}}"):
		f.note("inspect " + c.args[len(c.args)-1])
		if f.registryDown {
			return fakeAnswer{stdout: ceLocalID + "\n"}
		}
		return fakeAnswer{status: 1}
	case strings.HasPrefix(line, "docker image inspect --format {{range .RepoDigests}}"):
		return fakeAnswer{stdout: ceRepoDigests}
	case strings.HasPrefix(line, "docker buildx imagetools inspect"):
		f.note("registry " + c.args[len(c.args)-1])
		return fakeAnswer{status: 1, stderr: "registry unreachable\n"}
	case strings.Contains(line, "exec -T gitlab cat "):
		f.note("exceptions")
		return fakeAnswer{stdout: "{\"a\":1}\n"}
	case c.name == "go" && c.args[0] == "build":
		return fakeAnswer{}
	case c.name == "go" && c.args[0] == "run":
		f.note("stamp " + filepath.Base(c.args[len(c.args)-1]))
		return fakeAnswer{}
	case strings.HasSuffix(c.name, "audit_e2e_coverage"):
		f.note("gate " + c.args[0])
		if c.args[0] == "-check-release" {
			return fakeAnswer{status: f.releaseGate}
		}
		return fakeAnswer{status: f.gateStatus}
	case c.name == "gotestsum":
		if slices.Contains(c.args, "-run") {
			f.note("final pass")
			return fakeAnswer{status: f.testsStatus}
		}
		f.note("main pass")
		if f.afterMainPass != nil {
			f.afterMainPass()
		}
		return fakeAnswer{status: f.testsStatus}
	}
	return fakeAnswer{}
}

// runAgainst prepares a test orchestrator for a whole run against a stub
// instance, with the Bitbucket fixture answered by the same stub and no docker
// CLI for the seeds, which are tested on their own.
func runAgainst(t *testing.T, stub *stubInstance, fakes *runFakes) *testOrchestrator {
	t.Helper()
	to := newTestOrchestrator(t, fakes.answer)
	to.http = &http.Client{Transport: handlerTransport{stub}}
	to.lookPath = func(name string) (string, error) { return "", errors.New("not on PATH: " + name) }
	to.set("E2E_DOCKER_GITLAB_URL", "http://gitlab.invalid")
	to.set("E2E_DOCKER_BITBUCKET_URL", "http://bitbucket.invalid")
	to.set("E2E_REPORT_DIR", filepath.Join(to.root, "reports"))
	return to
}

// findCalls returns the recorded commands whose program is name.
func findCalls(to *testOrchestrator, name string) []command {
	var out []command
	for _, c := range to.runner.calls {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

// gateCall returns the last call of cmd/audit_e2e_coverage in the mode named,
// or a command with no arguments when there was none.
func gateCall(to *testOrchestrator, mode string) command {
	var found command
	for _, c := range to.runner.calls {
		if strings.HasSuffix(c.name, "audit_e2e_coverage") && len(c.args) > 0 && c.args[0] == mode {
			found = c
		}
	}
	return found
}

// envValue returns a variable of a command's environment and whether it is
// there.
func envValue(c command, key string) (string, bool) {
	for _, entry := range c.env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// TestRun_Arguments_AreRefusedWithUsage holds a run asked for wrongly to the
// usage status, before anything starts.
func TestRun_Arguments_AreRefusedWithUsage(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "nothing"},
		{name: "unknown runtime", args: []string{"xe", "./x/"}},
		{name: "no packages", args: []string{"ce"}},
		{name: "separator alone", args: []string{"ee", "--"}},
		{name: "a runtime alone", args: []string{"ee-free"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			if got := to.run(context.Background(), tc.args); got != usageStatus {
				t.Fatalf("run = %d, want %d", got, usageStatus)
			}
			if len(to.runner.calls) != 0 {
				t.Fatalf("calls = %q, want none", to.runner.lines())
			}
			if !strings.Contains(to.errOut.String(), "usage: dockerrun <ce|ee|ee-free>") {
				t.Fatalf("stderr = %q, want the usage", to.errOut.String())
			}
		})
	}
}

// TestRun_CompleteCERun_RunsEveryStepInOrderOnOneStack holds a complete ce
// run to its lifecycle: the stack is cleaned up, the images are held to the
// registry, the stack starts, the release gate runs before the tests, the
// main pass, then the throttle probe alone in a final pass on the same stack,
// then the skip gate over both streams, and the exceptions log is saved
// before the one teardown.
func TestRun_CompleteCERun_RunsEveryStepInOrderOnOneStack(t *testing.T) {
	stub := &stubInstance{}
	fakes := &runFakes{}
	to := runAgainst(t, stub, fakes)
	to.set("E2E_GATE_SKIPS", "true")
	to.set("E2E_EXTERNAL_NETWORK", "true")
	to.set("E2E_COVERPKG", "./test/e2e/internal/fixture")
	to.set(callsDirVariable, filepath.Join(to.root, "calls"))

	if got := to.run(context.Background(), []string{"ce", "--", "./test/e2e/gitlab/common/"}); got != 0 {
		t.Fatalf("run = %d, want 0; stdout:\n%s\nstderr:\n%s", got, to.out, to.errOut)
	}
	want := []string{
		"down",
		"inspect gitlab/gitlab-ce:latest",
		"inspect gitlab/gitlab-runner:latest",
		"up",
		"gate -check-release",
		"stamp e2e-ce-coverprofile.complete.pending",
		"main pass",
		"stamp e2e-ce-final-coverprofile.complete.pending",
		"final pass",
		"gate -check-skips",
		"exceptions",
		"down",
	}
	if !slices.Equal(fakes.events, want) {
		t.Fatalf("events =\n%q\nwant\n%q", fakes.events, want)
	}

	passes := findCalls(to, "gotestsum")
	main, final := passes[0], passes[1]
	reports := filepath.Join(to.root, "reports")
	if got := strings.Join(main.args, " "); !strings.HasSuffix(got,
		"-- -tags e2e -p 1 -count=1 -coverpkg=./test/e2e/internal/fixture -coverprofile="+filepath.Join(reports, "e2e-ce-coverprofile.out")+" ./test/e2e/gitlab/common/") {
		t.Errorf("main pass args = %q", got)
	}
	if got := strings.Join(final.args, " "); !strings.HasSuffix(got,
		"-timeout 1800s -run ^TestAuthThrottle_InvalidTokens_SpendTheAddressUnauthenticatedAllowance$ ./test/e2e/gitlab/ce/") ||
		!strings.Contains(got, "--jsonfile "+filepath.Join(reports, "e2e-ce-final-log.json")) {
		t.Errorf("final pass args = %q", got)
	}
	for _, check := range []struct {
		name      string
		pass      command
		key, want string
		present   bool
	}{
		{"main probe off", main, throttleProbeSwitch, "false", true},
		{"final probe on", final, throttleProbeSwitch, "true", true},
		{"main mode", main, "E2E_MODE", "docker", true},
		{"main token", main, "GITLAB_TOKEN", "glpat-e2e", true},
		{"main external network", main, "E2E_EXTERNAL_NETWORK", "true", true},
		{"main calls", main, callsDirVariable, filepath.Join(to.root, "calls"), true},
		{"final records no calls", final, callsDirVariable, "", false},
	} {
		t.Run(check.name, func(t *testing.T) {
			got, ok := envValue(check.pass, check.key)
			if ok != check.present || got != check.want {
				t.Errorf("%s in the pass's environment = (%q, %v), want (%q, %v)", check.key, got, ok, check.want, check.present)
			}
		})
	}

	if got, want := strings.Join(gateCall(to, "-check-release").args, " "), "-check-release -gitlab-version 19.6.0 -complete"; got != want {
		t.Errorf("release gate args = %q, want %q", got, want)
	}
	skips := gateCall(to, "-check-skips")
	if got, want := strings.Join(skips.args, " "),
		"-check-skips -runtime ce -results "+filepath.Join(reports, "e2e-ce-log.json")+" -final-results "+filepath.Join(reports, "e2e-ce-final-log.json"); got != want {
		t.Errorf("skip gate args = %q, want %q", got, want)
	}

	assertPaths(t, true, filepath.Join(reports, "e2e-ce-output.txt"), filepath.Join(reports, "e2e-ce-final-output.txt"),
		filepath.Join(reports, "e2e-ce-gitlab-exceptions.json"))
	envDocker, _ := os.ReadFile(to.envDockerFile())
	assertLines(t, string(envDocker), []string{"GITLAB_TOKEN=glpat-e2e\n", "E2E_ROOT_TOKEN=root-oauth\n", "BITBUCKET_SERVER_TOKEN=bbt-e2e\n"}, nil)
	if !strings.Contains(to.out.String(), "GitLab under test: 19.6.0 (revision abc123), from gitlab/gitlab-ce:latest") {
		t.Errorf("stdout lacks the version line:\n%s", to.out)
	}
}

// TestRun_FailingPasses_DecideTheStatusAndDropTheStamps holds a complete
// run's status to the tests' when they failed and to the gate's when they
// passed, and its pending stamps to being kept only when it passed and the
// stamp was written whole. Each runs on a synctest bubble's clock, since the
// final pass waits for an instance that answers no more.
func TestRun_FailingPasses_DecideTheStatusAndDropTheStamps(t *testing.T) {
	cases := []passesCase{
		{name: "everything passed", want: 0, stamped: true, wantFinalPassEvent: true},
		{name: "tests failed", tests: 1, gate: 1, want: 1, wantFinalPassEvent: true},
		{name: "gate found a skip", gate: 1, want: 1, wantFinalPassEvent: true},
		{name: "gate could not judge", gate: 2, want: 2, wantFinalPassEvent: true},
		{name: "unready before the final pass", gate: 1, want: 1, finalPassUnready: true},
		{name: "passed with half a stamp", stampStatus: 1, want: 0, wantFinalPassEvent: true},
		{name: "passed with half a stamp that stays", stampStatus: 1, stampHeld: true, want: 0, wantFinalPassEvent: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, tc.hold)
		})
	}
}

// passesCase is one complete run: what its tests, its skip gate and its stamp
// answer, whether what the stamp wrote cannot be removed, whether GitLab is
// gone by the final pass, and what the run makes of them.
type passesCase struct {
	name               string
	tests, gate, want  int
	stampStatus        int
	stampHeld          bool
	stamped            bool
	finalPassUnready   bool
	wantFinalPassEvent bool
}

// hold makes the case's run and holds it to what the case wants.
func (tc passesCase) hold(t *testing.T) {
	stub := &stubInstance{}
	fakes := &runFakes{testsStatus: tc.tests, gateStatus: tc.gate}
	if tc.finalPassUnready {
		fakes.afterMainPass = func() { stub.unready.Store(true) }
	}
	to := runAgainst(t, stub, fakes)
	to.onTheBubblesClock(handlerTransport{stub})
	to.set("E2E_GATE_SKIPS", "true")
	to.set("E2E_COVERPKG", "./test/e2e/internal/fixture")
	to.runner.answer = func(c command) fakeAnswer {
		a := fakes.answer(c)
		if c.name == "go" && c.args[0] == "run" {
			pending := c.args[len(c.args)-1]
			if tc.stampHeld {
				holdPath(t, pending)
			} else {
				writeFile(t, pending, "stamp\n")
			}
			a.status = tc.stampStatus
		}
		return a
	}
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != tc.want {
		t.Fatalf("run = %d, want %d", got, tc.want)
	}
	if got := slices.Contains(fakes.events, "final pass"); got != tc.wantFinalPassEvent {
		t.Fatalf("final pass ran = %v, want %v; events %q", got, tc.wantFinalPassEvent, fakes.events)
	}
	if !slices.Contains(fakes.events, "gate -check-skips") {
		t.Fatalf("the skip gate did not run: %q", fakes.events)
	}
	_, err := os.Stat(filepath.Join(to.root, "reports", "e2e-ce-coverprofile.complete"))
	if (err == nil) != tc.stamped {
		t.Fatalf("stamp kept = %v, want %v", err == nil, tc.stamped)
	}
	if tc.finalPassUnready && !strings.Contains(to.errOut.String(), "the final pass does not run") {
		t.Fatalf("stderr = %q, want the final pass refused", to.errOut.String())
	}
}

// TestRun_ReportThatCannotBeRemoved_StopsBeforeAnythingStarts holds a run
// whose names an earlier run's files still hold to ending there: a stamp left
// standing would vouch for a profile it was not written for, and a final
// pass's stream would answer for a pass this run never made.
func TestRun_ReportThatCannotBeRemoved_StopsBeforeAnythingStarts(t *testing.T) {
	for _, held := range []string{
		"e2e-ce" + stampSuffix, "e2e-ce" + coverProfileSuffix, "e2e-ce-final" + stampSuffix + pendingSuffix,
		"e2e-ce-final-junit.xml", "e2e-ce-final-log.json", "e2e-ce-final-output.txt",
	} {
		t.Run(held, func(t *testing.T) {
			to := runAgainst(t, &stubInstance{}, &runFakes{})
			reports := filepath.Join(to.root, "reports")
			holdPath(t, filepath.Join(reports, held))
			if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 1 {
				t.Fatalf("run = %d, want 1", got)
			}
			if len(to.runner.calls) != 0 {
				t.Fatalf("calls = %q, want none", to.runner.lines())
			}
			assertLines(t, to.errOut.String(), []string{"ERROR: an earlier run's " + filepath.Join(reports, held) + " could not be removed"}, nil)
		})
	}
}

// TestRun_EarlierFinalPassReports_AreRemoved holds a run that makes no final
// pass to leaving none of an earlier one's reports, which the skip gate would
// read as its own.
func TestRun_EarlierFinalPassReports_AreRemoved(t *testing.T) {
	to := runAgainst(t, &stubInstance{}, &runFakes{})
	reports := filepath.Join(to.root, "reports")
	writeFile(t, filepath.Join(reports, "e2e-ce-final-junit.xml"), "old")
	writeFile(t, filepath.Join(reports, "e2e-ce-final-log.json"), "old")
	writeFile(t, filepath.Join(reports, "e2e-ce-final-output.txt"), "old")
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 0 {
		t.Fatalf("run = %d, want 0; stderr:\n%s", got, to.errOut)
	}
	left, err := filepath.Glob(filepath.Join(reports, "e2e-ce-final*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("an earlier final pass left %q (%v)", left, err)
	}
}

// TestRun_Interrupted_EndsTheFirstDownAndNotTheTeardown holds an interrupted
// run to the contexts its two removals of the stack get: the one it starts
// with is the interrupt's to end, and the teardown's is not.
func TestRun_Interrupted_EndsTheFirstDownAndNotTheTeardown(t *testing.T) {
	to := runAgainst(t, &stubInstance{}, &runFakes{})
	downs := to.hangsOn("no program of the run")
	interrupted, cancel := context.WithCancel(context.Background())
	cancel()
	to.run(interrupted, []string{"ce", "./test/e2e/gitlab/common/"})
	if !slices.Equal(*downs, []error{context.Canceled, nil}) {
		t.Fatalf("the downs ended on contexts that say %v, want the first cancelled and the teardown's live", *downs)
	}
}

// TestRun_ReleaseGate_StopsTheRunBeforeTheTests holds a GitLab the release
// gate refuses to stopping the run before any test, with the gate's status,
// and the stack still torn down. A run that is not complete asks the gate
// without -complete, so an older GitLab still runs there.
func TestRun_ReleaseGate_StopsTheRunBeforeTheTests(t *testing.T) {
	fakes := &runFakes{releaseGate: 1}
	to := runAgainst(t, &stubInstance{}, fakes)
	to.set("E2E_BITBUCKET", "false")
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 1 {
		t.Fatalf("run = %d, want 1", got)
	}
	if slices.Contains(fakes.events, "main pass") {
		t.Fatalf("the tests ran: %q", fakes.events)
	}
	if got := fakes.events[len(fakes.events)-2:]; !slices.Equal(got, []string{"exceptions", "down"}) {
		t.Fatalf("last events = %q, want the exceptions log saved and the stack down", got)
	}
	if got, want := strings.Join(gateCall(to, "-check-release").args, " "), "-check-release -gitlab-version 19.6.0"; got != want {
		t.Errorf("release gate args = %q, want %q", got, want)
	}
}

// TestRun_CompleteRun_OlderGitLab_StopsBeforeTheTests holds a complete run on
// a GitLab the release gate refuses under -complete, which an older release
// and the prerelease right after the table's are (issue 2144), to stopping
// before any test with the gate's status, the gate asked with -complete, and
// the stack still torn down.
func TestRun_CompleteRun_OlderGitLab_StopsBeforeTheTests(t *testing.T) {
	fakes := &runFakes{releaseGate: 1}
	to := runAgainst(t, &stubInstance{}, fakes)
	to.set("E2E_GATE_SKIPS", "true")
	to.set("E2E_EXTERNAL_NETWORK", "true")
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 1 {
		t.Fatalf("run = %d, want 1; stderr:\n%s", got, to.errOut)
	}
	if got, want := strings.Join(gateCall(to, "-check-release").args, " "), "-check-release -gitlab-version 19.6.0 -complete"; got != want {
		t.Errorf("release gate args = %q, want %q", got, want)
	}
	for _, step := range []string{"main pass", "final pass", "gate -check-skips"} {
		t.Run(step, func(t *testing.T) {
			if slices.Contains(fakes.events, step) {
				t.Errorf("%s ran after the release gate refused the run: %q", step, fakes.events)
			}
		})
	}
	if got := fakes.events[len(fakes.events)-2:]; !slices.Equal(got, []string{"exceptions", "down"}) {
		t.Fatalf("last events = %q, want the exceptions log saved and the stack down", got)
	}
}

// TestRun_CompleteRun_RegistryThatCannotAnswer_StopsBeforeTheStack holds a
// complete run whose registry cannot say which image each tag names today to
// stopping before compose starts anything (issue 2144): both images are asked
// about and named as errors, the refusal names both ways out, nothing is
// started, and the stack is still torn down.
func TestRun_CompleteRun_RegistryThatCannotAnswer_StopsBeforeTheStack(t *testing.T) {
	fakes := &runFakes{registryDown: true}
	to := runAgainst(t, &stubInstance{}, fakes)
	to.set("E2E_GATE_SKIPS", "true")
	to.set("E2E_EXTERNAL_NETWORK", "true")
	if got := to.run(context.Background(), []string{"ee", "./test/e2e/gitlab/common/"}); got != 1 {
		t.Fatalf("run = %d, want 1; stderr:\n%s", got, to.errOut)
	}
	want := []string{
		"down",
		"inspect gitlab/gitlab-ee:latest", "registry gitlab/gitlab-ee:latest",
		"inspect gitlab/gitlab-runner:latest", "registry gitlab/gitlab-runner:latest",
		"exceptions", "down",
	}
	if !slices.Equal(fakes.events, want) {
		t.Fatalf("events =\n%q\nwant\n%q", fakes.events, want)
	}
	assertLines(t, to.errOut.String(), []string{
		"ERROR: gitlab/gitlab-ee:latest: docker buildx imagetools inspect could not ask the registry which image its tag names now\n",
		"ERROR: gitlab/gitlab-runner:latest: docker buildx imagetools inspect could not ask the registry which image its tag names now\n",
		"ERROR: this run was asked to be complete (E2E_GATE_SKIPS=true)",
		"  gitlab/gitlab-ee:latest\n", "  gitlab/gitlab-runner:latest\n",
		"GITLAB_IMAGE=gitlab/gitlab-ee:", "E2E_GATE_SKIPS=false, which is not a complete run",
	}, []string{"WARN: gitlab/gitlab-ee:latest", "keeping the local image"})
}

// TestRun_RegistryThatCannotAnswer_RunThatIsNotComplete_GoesAhead holds a run
// not asked to be complete to what it did before issue 2144: an image the
// registry could not be asked about is kept with a warning, and the run
// starts the stack and runs its tests.
func TestRun_RegistryThatCannotAnswer_RunThatIsNotComplete_GoesAhead(t *testing.T) {
	fakes := &runFakes{registryDown: true}
	to := runAgainst(t, &stubInstance{}, fakes)
	to.set("E2E_BITBUCKET", "false")
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 0 {
		t.Fatalf("run = %d, want 0; stderr:\n%s", got, to.errOut)
	}
	for _, step := range []string{"up", "gate -check-release", "main pass"} {
		t.Run(step, func(t *testing.T) {
			if !slices.Contains(fakes.events, step) {
				t.Errorf("the run did not reach %s: %q", step, fakes.events)
			}
		})
	}
	assertLines(t, to.errOut.String(), []string{
		"WARN: gitlab/gitlab-ce:latest: docker buildx imagetools inspect could not ask the registry which image its tag names now; keeping the local image " + ceLocalID + "\n",
		"WARN: gitlab/gitlab-runner:latest: docker buildx imagetools inspect could not ask the registry",
	}, []string{"ERROR: "})
}

// TestRun_StackThatDoesNotStart_ExitsWithComposeStatus holds a compose up
// that failed to ending the run with compose's status, after the teardown.
func TestRun_StackThatDoesNotStart_ExitsWithComposeStatus(t *testing.T) {
	fakes := &runFakes{upStatus: 17}
	to := runAgainst(t, &stubInstance{}, fakes)
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 17 {
		t.Fatalf("run = %d, want 17", got)
	}
	if want := []string{"down", "inspect gitlab/gitlab-ce:latest", "inspect gitlab/gitlab-runner:latest", "up", "exceptions", "down"}; !slices.Equal(fakes.events, want) {
		t.Fatalf("events = %q, want %q", fakes.events, want)
	}
}

// TestRun_KeepStack_LeavesTheStackUp holds E2E_KEEP_STACK to saving the
// exceptions log and taking nothing down.
func TestRun_KeepStack_LeavesTheStackUp(t *testing.T) {
	fakes := &runFakes{}
	to := runAgainst(t, &stubInstance{}, fakes)
	to.set("E2E_KEEP_STACK", "true")
	to.set("E2E_BITBUCKET", "false")
	if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 0 {
		t.Fatalf("run = %d, want 0", got)
	}
	if got := fakes.events[len(fakes.events)-1]; got != "exceptions" {
		t.Fatalf("last event = %q, want the exceptions log and no down", got)
	}
}

// TestRun_CompleteRunThatCannotBe_IsRefusedBeforeDocker holds a run asked to
// be complete that cannot be to the usage status, every reason said, and
// nothing started: no docker, not even git.
func TestRun_CompleteRunThatCannotBe_IsRefusedBeforeDocker(t *testing.T) {
	cases := []struct {
		name     string
		vars     map[string]string
		named    string
		want     []string
		unwanted []string
	}{
		{name: "no external network", vars: map[string]string{"E2E_EXTERNAL_NETWORK": "false"}, want: []string{"  E2E_EXTERNAL_NETWORK is 'false'"}},
		{name: "no external network in the named file", named: "E2E_EXTERNAL_NETWORK=false\n", want: []string{"  E2E_EXTERNAL_NETWORK is 'false'"}},
		{
			name: "no bitbucket", vars: map[string]string{"E2E_EXTERNAL_NETWORK": "true", "E2E_BITBUCKET": "false"},
			want: []string{"  E2E_BITBUCKET is 'false'"}, unwanted: []string{"E2E_EXTERNAL_NETWORK is"},
		},
		{
			name: "probe switch in the environment", vars: map[string]string{"E2E_EXTERNAL_NETWORK": "true", throttleProbeSwitch: "true"},
			want: []string{"  E2E_AUTH_THROTTLE_PROBE is 'true', so the main pass would run the throttle probe"}, unwanted: []string{"E2E_EXTERNAL_NETWORK is", "E2E_BITBUCKET is"},
		},
		{
			name: "probe switch in the named file", named: "E2E_AUTH_THROTTLE_PROBE=true\n", vars: map[string]string{"E2E_EXTERNAL_NETWORK": "true"},
			want: []string{"  E2E_AUTH_THROTTLE_PROBE is 'true'"},
		},
		// godotenv, which the harness reads the files with, takes these too,
		// so the switch they set is refused rather than hidden.
		{name: "probe switch yaml style", named: "E2E_AUTH_THROTTLE_PROBE: true\n", want: []string{"  E2E_AUTH_THROTTLE_PROBE is 'true'"}},
		{name: "probe switch spaced", named: "E2E_AUTH_THROTTLE_PROBE = true\n", want: []string{"  E2E_AUTH_THROTTLE_PROBE is 'true'"}},
		{
			name: "probe switch after an unset reference", named: "GH_TOKEN=x\nA=$NOT_SET_ANYWHERE_E2E\nE2E_AUTH_THROTTLE_PROBE=true\n",
			want: []string{"  E2E_AUTH_THROTTLE_PROBE is 'true'"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			to.set("E2E_GATE_SKIPS", "true")
			for key, value := range tc.vars {
				to.set(key, value)
			}
			if tc.named != "" {
				named := filepath.Join(t.TempDir(), "named.env")
				writeFile(t, named, tc.named)
				to.set("E2E_ENV_FILE", named)
			}
			if got := to.run(context.Background(), []string{"ce", "--", "./test/e2e/gitlab/common/"}); got != usageStatus {
				t.Fatalf("run = %d, want %d", got, usageStatus)
			}
			if len(to.runner.calls) != 0 {
				t.Fatalf("calls = %q, want none", to.runner.lines())
			}
			assertLines(t, to.errOut.String(), append([]string{
				"ERROR: this run was asked to be complete (E2E_GATE_SKIPS=true) and cannot be:",
				"E2E_GATE_SKIPS=false, which is not a complete run",
			}, tc.want...), tc.unwanted)
		})
	}
}

// TestRun_ProbeSwitch_IsOffForEveryChildOfACompleteRun holds a complete run
// that was not refused to handing every program it starts the throttle
// probe's switch off, and a run not asked to be complete to keeping the
// switch it was given.
func TestRun_ProbeSwitch_IsOffForEveryChildOfACompleteRun(t *testing.T) {
	cases := []struct {
		name, complete, probe, want string
	}{
		{name: "complete run", complete: "true", want: "false"},
		{name: "run not asked to be complete", complete: "false", probe: "true", want: "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakes := &runFakes{upStatus: 1}
			to := runAgainst(t, &stubInstance{}, fakes)
			to.set("E2E_GATE_SKIPS", tc.complete)
			to.set("E2E_EXTERNAL_NETWORK", "true")
			if tc.probe != "" {
				to.set(throttleProbeSwitch, tc.probe)
			}
			named := filepath.Join(t.TempDir(), "named.env")
			writeFile(t, named, "GH_TOKEN=x\n")
			to.set("E2E_ENV_FILE", named)
			if got := to.run(context.Background(), []string{"ce", "./test/e2e/gitlab/common/"}); got != 1 {
				t.Fatalf("run = %d, want compose's 1", got)
			}
			docker := findCalls(to, "docker")
			if len(docker) == 0 {
				t.Fatal("docker was never started")
			}
			for _, c := range docker {
				if got, _ := envValue(c, throttleProbeSwitch); got != tc.want {
					t.Fatalf("%q saw %s=%q, want %q", commandLine(c), throttleProbeSwitch, got, tc.want)
				}
			}
		})
	}
}

// TestStartStack_EE_HandsTheActivationCodeOnlyWithoutACachedLicense holds
// compose up to carrying the Bitbucket profile, a fresh admin password for
// the fixture, and on ee the activation code, which a cached license makes
// unnecessary, and to handing none to an ee-free run, whatever the settings
// carry.
func TestStartStack_EE_HandsTheActivationCodeOnlyWithoutACachedLicense(t *testing.T) {
	code := strings.Repeat("A1", 12)
	cases := []struct {
		name, runtime, cached, want string
		line                        string
	}{
		{name: "ce", runtime: "ce", want: ""},
		{name: "ee-free beside a code", runtime: "ee-free", want: "", line: "Starting ephemeral GitLab EE without a license"},
		{name: "ee with a code", runtime: "ee", want: code, line: "Passing Enterprise activation code"},
		{name: "ee with a cached license", runtime: "ee", cached: "a license", want: "", line: "Reusing cached Enterprise license"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			to.set("GITLAB_ACTIVATION_CODE", code)
			if tc.cached != "" {
				writeFile(t, filepath.Join(to.root, defaultLicenseCache), tc.cached)
			}
			cfg, _ := to.resolve([]string{tc.runtime, "./x/"})
			if got := to.startStack(context.Background(), cfg); got != 0 {
				t.Fatalf("startStack = %d", got)
			}
			up := to.runner.calls[0]
			if got, _ := envValue(up, "GITLAB_ACTIVATION_CODE"); got != tc.want {
				t.Fatalf("activation code = %q, want %q", got, tc.want)
			}
			if got, _ := envValue(up, "E2E_BITBUCKET_ADMIN_PASSWORD"); got != strings.Repeat("ab", 16) {
				t.Fatalf("Bitbucket password = %q", got)
			}
			if !strings.HasSuffix(commandLine(up), "--profile bitbucket up -d") {
				t.Fatalf("up = %q", commandLine(up))
			}
			if tc.line != "" && !strings.Contains(to.out.String(), tc.line) {
				t.Fatalf("stdout = %q, want %q", to.out.String(), tc.line)
			}
		})
	}
}

// TestResolve_Settings_AreReadIntoTheRunsConfiguration holds the defaults
// and the overrides a run is resolved with.
func TestResolve_Settings_AreReadIntoTheRunsConfiguration(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	cfg, _ := to.resolve([]string{"ee", "--", "-run", "X", "./p/"})
	if !slices.Equal(cfg.goTestArgs, []string{"-run", "X", "./p/"}) || cfg.edition != "EE" ||
		cfg.gitlabImage != "gitlab/gitlab-ee:latest" || cfg.runnerImage != "gitlab/gitlab-runner:latest" ||
		cfg.reportDir != filepath.Join(to.root, "dist", "e2e-reports") || cfg.reportName != "e2e-ee" ||
		cfg.finalName != "e2e-ee-final" || cfg.gotestsum != "gotestsum" || !cfg.bitbucket || cfg.complete || cfg.final != nil ||
		cfg.addresses.BitbucketURL != "http://localhost:7990" {
		t.Fatalf("defaults = %+v", cfg)
	}

	to.set("E2E_REPORT_DIR", "/abs/reports")
	to.set("E2E_REPORT_NAME", "stem")
	to.set("GITLAB_IMAGE", "registry.example/gitlab-ee:19.6.0-ee.0")
	to.set("E2E_GATE_SKIPS", "true")
	to.set("E2E_BITBUCKET", "TRUE")
	to.set("E2E_DOCKER_GITLAB_URL", "http://")
	cfg, _ = to.resolve([]string{"ee", "./p/"})
	if cfg.reportDir != "/abs/reports" || cfg.finalName != "stem-final" || cfg.gitlabImage != "registry.example/gitlab-ee:19.6.0-ee.0" ||
		!cfg.complete || cfg.final != nil || cfg.bitbucket {
		t.Fatalf("overrides = %+v", cfg)
	}
	if !strings.Contains(to.errOut.String(), "dockerrun: WARN") {
		t.Fatalf("stderr = %q, want the address warning", to.errOut.String())
	}
}

// TestResolve_EEFree_IsTheEnterpriseImageWithoutALicense holds the runtime of
// an Enterprise Edition build without a license to that image, to reports of
// its own, so they never stand for the licensed run's, and to the final pass
// the ce package needs, on a complete run.
func TestResolve_EEFree_IsTheEnterpriseImageWithoutALicense(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	to.set("E2E_GATE_SKIPS", "true")
	cfg, status := to.resolve([]string{"ee-free", "./p/"})
	if status != 0 {
		t.Fatalf("resolve = %d, want 0; stderr:\n%s", status, to.errOut)
	}
	if cfg.runtime != "ee-free" || cfg.edition != "EE without a license" || cfg.gitlabImage != "gitlab/gitlab-ee:latest" ||
		cfg.reportName != "e2e-ee-free" || cfg.final == nil || *cfg.final != finalPasses["ce"] {
		t.Fatalf("ee-free = %+v", cfg)
	}
}

// TestPrepareReports_Directories_MustBeAbsoluteAndAreCleared holds the calls
// and coverage directories to being refused when relative and emptied
// otherwise.
func TestPrepareReports_Directories_MustBeAbsoluteAndAreCleared(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	cfg := to.testConfig(t)
	calls := filepath.Join(to.root, "calls")
	writeFile(t, filepath.Join(calls, "old.json"), "{}")
	to.set(callsDirVariable, calls)
	if got := to.prepareReports(cfg); got != 0 {
		t.Fatalf("prepareReports = %d", got)
	}
	if entries, _ := os.ReadDir(calls); len(entries) != 0 {
		t.Fatalf("the calls directory holds %d entries", len(entries))
	}

	to.set("E2E_COVER_DIR", "relative/cover")
	if got := to.prepareReports(cfg); got != 1 {
		t.Fatalf("prepareReports with a relative directory = %d, want 1", got)
	}
	if !strings.Contains(to.errOut.String(), "E2E_COVER_DIR must be absolute, and is relative/cover") {
		t.Fatalf("stderr = %q", to.errOut.String())
	}
}

// hangsOn runs the program whose line holds text until its context ends, and
// every other one at once. It returns what the context of each down said when
// that down ended.
func (to *testOrchestrator) hangsOn(text string) *[]error {
	downs := new([]error)
	to.exec = runnerFunc(func(ctx context.Context, c command) (int, error) {
		line, status := commandLine(c), 0
		if strings.Contains(line, text) {
			<-ctx.Done()
			status = 1
		}
		if strings.Contains(line, " down ") {
			*downs = append(*downs, ctx.Err())
		}
		return status, nil
	})
	return downs
}

// TestComposeDown_EveryRemoval_EndsWithinItsOwnTime holds each removal of the
// stack to ten minutes of its own: the first one, which nothing else bounds
// and an interrupt ends, and the teardown's, which a copy of the log that
// hangs leaves whole and an interrupted run does not cut short.
func TestComposeDown_EveryRemoval_EndsWithinItsOwnTime(t *testing.T) {
	t.Run("a down that hangs is given up and said", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			to, start := newTestOrchestrator(t, nil), time.Now()
			to.hangsOn(" down ")
			if got := to.composeDown(context.Background(), to.testConfig(t), false); got != 1 {
				t.Fatalf("composeDown = %d, want compose's 1", got)
			}
			if took := time.Since(start); took != downTimeout {
				t.Fatalf("the down was given %v, want %v", took, downTimeout)
			}
			assertLines(t, to.errOut.String(), []string{"WARN: docker compose down did not end within 10m0s"}, nil)
		})
	})
	t.Run("an interrupt ends the first down", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			to, start := newTestOrchestrator(t, nil), time.Now()
			to.hangsOn(" down ")
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(time.Second, cancel)
			to.composeDown(ctx, to.testConfig(t), false)
			if took := time.Since(start); took != time.Second {
				t.Fatalf("the down went on for %v after a second", took)
			}
			if to.errOut.Len() != 0 {
				t.Fatalf("stderr = %q, want nothing said of its time", to.errOut)
			}
		})
	})
	t.Run("a copy that hangs leaves the down its time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			to, start := newTestOrchestrator(t, nil), time.Now()
			downs := to.hangsOn(" cat ")
			interrupted, cancel := context.WithCancel(context.Background())
			cancel()
			if got := to.teardown(interrupted, to.testConfig(t), 0, 0); got != 0 {
				t.Fatalf("teardown = %d, want 0", got)
			}
			if took := time.Since(start); took != exceptionsTimeout {
				t.Fatalf("the copy was given %v, want %v", took, exceptionsTimeout)
			}
			if !slices.Equal(*downs, []error{nil}) {
				t.Fatalf("the downs ended on contexts that say %v, want one on a live context", *downs)
			}
		})
	})
}

// TestTeardown_Status_ReportsTheTeardownOnlyWhenTheRunPassed holds the exit
// status to the tests' when they failed, the teardown's when they passed,
// and the provisioning's when the tests never ran.
func TestTeardown_Status_ReportsTheTeardownOnlyWhenTheRunPassed(t *testing.T) {
	cases := []struct {
		name                       string
		runStatus, exit, downState int
		want                       int
	}{
		{name: "passed and down", runStatus: 0, want: 0},
		{name: "passed and down failed", runStatus: 0, downState: 3, want: 3},
		{name: "failed and down failed", runStatus: 1, downState: 3, want: 1},
		{name: "never tested", runStatus: -1, exit: 5, downState: 3, want: 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, func(c command) fakeAnswer {
				if strings.Contains(commandLine(c), " down ") {
					return fakeAnswer{status: tc.downState}
				}
				return fakeAnswer{status: 1}
			})
			if got := to.teardown(context.Background(), to.testConfig(t), tc.runStatus, tc.exit); got != tc.want {
				t.Fatalf("teardown = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestProvisionWithRetries_Failures_AreRetriedThreeTimes holds provisioning
// to three attempts five seconds apart before the run gives up.
func TestProvisionWithRetries_Failures_AreRetriedThreeTimes(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	cfg := to.testConfig(t)
	cfg.gitlabURL = "http://127.0.0.1:1"
	to.set("E2E_ROOT_AUTH_ATTEMPTS", "1")
	to.http = &http.Client{Transport: refusingTransport{}}
	err := to.provisionWithRetries(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("provisionWithRetries = %v", err)
	}
	if got := strings.Count(to.out.String(), "retrying in 5s"); got != 2 {
		t.Fatalf("retries announced = %d, want 2", got)
	}
}

// refusingTransport answers every request with a connection error.
type refusingTransport struct{}

// RoundTrip refuses the request.
func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

// TestRunFromTheProcess_NoArguments_IsAUsageError holds the process entry
// to finding the repository root above the package and refusing a run asked
// for without arguments, starting nothing.
func TestRunFromTheProcess_NoArguments_IsAUsageError(t *testing.T) {
	if got := run(context.Background(), nil); got != usageStatus {
		t.Fatalf("run = %d, want %d", got, usageStatus)
	}
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "test", "e2e", "internal", "dockerrun")); statErr != nil {
		t.Fatalf("repoRoot = %s, which does not hold this package", root)
	}
	t.Setenv("DOCKERRUN_TEST_VARIABLE", "a=b")
	if got := processEnvironment()["DOCKERRUN_TEST_VARIABLE"]; got != "a=b" {
		t.Fatalf("processEnvironment = %q", got)
	}
	if got := randomHex(8); len(got) != 16 {
		t.Fatalf("randomHex(8) = %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if slept := sleepContext(ctx, time.Millisecond); slept != nil {
		t.Fatalf("sleepContext = %v", slept)
	}
	cancel()
	if slept := sleepContext(ctx, time.Hour); !errors.Is(slept, context.Canceled) {
		t.Fatalf("sleepContext after cancel = %v", slept)
	}
}

// TestHeadCommit_GitThatCannotSay_IsUnknown holds the commit to git's answer
// and to unknown where git cannot give one.
func TestHeadCommit_GitThatCannotSay_IsUnknown(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: 128} })
	if got := to.headCommit(context.Background()); got != "unknown" {
		t.Fatalf("headCommit = %q", got)
	}
}

// TestMakefile_CompleteRunTargets_AskForItAndLeaveTheNetworkToTheRun holds
// the two complete-run targets to asking for a complete run and to setting
// no E2E_EXTERNAL_NETWORK, since a value in the process environment would
// outrank the false a caller wrote in .env.
func TestMakefile_CompleteRunTargets_AskForItAndLeaveTheNetworkToTheRun(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	makefile := string(content)
	if !strings.Contains(makefile, "e2e_complete_run_env = E2E_GATE_SKIPS=\"$${E2E_GATE_SKIPS:-true}\"\n") {
		t.Fatal("the Makefile no longer defines e2e_complete_run_env")
	}
	for _, target := range []string{"test-e2e-ce:", "test-e2e-ee:"} {
		t.Run(target, func(t *testing.T) {
			start := strings.Index(makefile, "\n"+target)
			if start < 0 {
				t.Fatalf("no %s target", target)
			}
			recipe := makefile[start:]
			recipe = recipe[:strings.Index(recipe, "\n\n")]
			if !strings.Contains(recipe, "\t$(e2e_complete_run_env) \\\n") || !strings.Contains(recipe, "$(E2E_DOCKER_RUN) ") {
				t.Fatalf("recipe does not ask the orchestrator for a complete run:\n%s", recipe)
			}
			if strings.Contains(recipe, "E2E_EXTERNAL_NETWORK") {
				t.Fatalf("recipe sets E2E_EXTERNAL_NETWORK:\n%s", recipe)
			}
		})
	}
}
