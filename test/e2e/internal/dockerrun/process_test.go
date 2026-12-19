// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAnswer is what a fake program writes and exits with.
type fakeAnswer struct {
	stdout string
	stderr string
	status int
	err    error
}

// fakeRunner stands in for every program the orchestrator starts. It records
// each command and answers with what answer returns for it, writing the
// answer's output to the command's writers as a program would.
type fakeRunner struct {
	mu     sync.Mutex
	calls  []command
	answer func(c command) fakeAnswer
}

// run records the command and answers it.
func (f *fakeRunner) run(_ context.Context, c command) (int, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	a := fakeAnswer{}
	if f.answer != nil {
		a = f.answer(c)
	}
	if c.stdout != nil {
		_, _ = io.WriteString(c.stdout, a.stdout)
	}
	if c.stderr != nil {
		_, _ = io.WriteString(c.stderr, a.stderr)
	}
	return a.status, a.err
}

// lines returns every recorded command as the program and its arguments,
// joined by spaces.
func (f *fakeRunner) lines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.calls))
	for _, c := range f.calls {
		out = append(out, strings.Join(append([]string{c.name}, c.args...), " "))
	}
	return out
}

// runnerFunc is a command runner made of one function, for a test that looks
// at the context a program is started with.
type runnerFunc func(ctx context.Context, c command) (int, error)

// run calls the function.
func (f runnerFunc) run(ctx context.Context, c command) (int, error) { return f(ctx, c) }

// commandLine is the program and arguments of a command, joined by spaces.
func commandLine(c command) string {
	return strings.Join(append([]string{c.name}, c.args...), " ")
}

// assertLines checks that text holds every wanted string and none of the
// unwanted ones.
func assertLines(t *testing.T, text string, wanted, unwanted []string) {
	t.Helper()
	for _, line := range wanted {
		if !strings.Contains(text, line) {
			t.Errorf("text lacks %q:\n%s", line, text)
		}
	}
	for _, line := range unwanted {
		if strings.Contains(text, line) {
			t.Errorf("text has %q:\n%s", line, text)
		}
	}
}

// assertPaths checks that each path exists when exist is true and is absent
// otherwise.
func assertPaths(t *testing.T, exist bool, paths ...string) {
	t.Helper()
	for _, path := range paths {
		_, err := os.Stat(path)
		switch {
		case exist && err != nil:
			t.Errorf("%s: %v", path, err)
		case !exist && !os.IsNotExist(err):
			t.Errorf("%s was left", path)
		}
	}
}

// assertCommands checks that some command line carries each wanted text.
func assertCommands(t *testing.T, lines []string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, want) }) {
			t.Errorf("no command carried %q", want)
		}
	}
}

// testOrchestrator is an orchestrator over a fake runner, a temporary root,
// captured output and waits that return at once, with the sleeps it was
// asked for recorded.
type testOrchestrator struct {
	*orchestrator
	runner *fakeRunner
	out    *bytes.Buffer
	errOut *bytes.Buffer
	slept  []time.Duration
}

// newTestOrchestrator builds a testOrchestrator rooted in a fresh directory.
func newTestOrchestrator(t *testing.T, answer func(c command) fakeAnswer) *testOrchestrator {
	t.Helper()
	runner := &fakeRunner{answer: answer}
	to := &testOrchestrator{runner: runner, out: &bytes.Buffer{}, errOut: &bytes.Buffer{}}
	to.orchestrator = &orchestrator{
		root:   t.TempDir(),
		stdout: to.out,
		stderr: to.errOut,
		vars:   map[string]string{},
		exec:   runner,
		http:   &http.Client{Timeout: 10 * time.Second},
		sleep: func(ctx context.Context, d time.Duration) error {
			to.slept = append(to.slept, d)
			return ctx.Err()
		},
		randomHex: func(n int) string { return strings.Repeat("ab", n) },
		lookPath:  func(name string) (string, error) { return "/usr/bin/" + name, nil },
		homeDir:   t.TempDir(),
		now:       func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
	return to
}

// testConfig is the configuration of a ce run that names one package,
// resolved against the test orchestrator's root.
func (to *testOrchestrator) testConfig(t *testing.T) *runConfig {
	t.Helper()
	cfg, status := to.resolve([]string{"ce", "./test/e2e/gitlab/common/"})
	if cfg == nil {
		t.Fatalf("resolve refused a valid run with status %d", status)
	}
	return cfg
}

// TestExecRunner_ExitStatus_IsReturnedAndAStartFailureIsAnError holds the
// real runner to the contract the orchestrator reads: a program's exit
// status comes back as the status, and only a program that could not be
// started is an error.
func TestExecRunner_ExitStatus_IsReturnedAndAStartFailureIsAnError(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on this host")
	}
	cases := []struct {
		name       string
		c          command
		wantStatus int
		wantErr    bool
	}{
		{name: "success", c: command{name: "sh", args: []string{"-c", "exit 0"}}},
		{name: "failure", c: command{name: "sh", args: []string{"-c", "exit 3"}}, wantStatus: 3},
		{name: "missing", c: command{name: "dockerrun-no-such-program"}, wantStatus: -1, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, err := execRunner{}.run(context.Background(), tc.c)
			if status != tc.wantStatus || (err != nil) != tc.wantErr {
				t.Fatalf("run = (%d, %v), want (%d, error %v)", status, err, tc.wantStatus, tc.wantErr)
			}
		})
	}
}

// TestExecRunner_Interrupted_EndsAfterItsGrace holds a command with a grace
// to being asked to stop by an interrupt when its context ends, and to being
// reported as a failure rather than an error.
func TestExecRunner_Interrupted_EndsAfterItsGrace(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep on this host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	status, err := execRunner{}.run(ctx, command{name: "sleep", args: []string{"30"}, grace: time.Second})
	if err != nil || status == 0 {
		t.Fatalf("run = (%d, %v), want a failing status and no error", status, err)
	}
}

// TestExecRunner_OutputHeldOpenPastTheGrace_KeepsTheProgramsStatus holds a
// program that exits while a process it started still holds its output open
// to being reported with its own status and a warning once the grace runs
// out, rather than as one that could not be started.
func TestExecRunner_OutputHeldOpenPastTheGrace_KeepsTheProgramsStatus(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on this host")
	}
	var stdout, stderr bytes.Buffer
	t.Cleanup(func() { endLeftChild(t, &stdout) })
	status, err := execRunner{}.run(context.Background(), command{
		name: "sh", args: []string{"-c", "sleep 20 & echo ready $!; exit 0"},
		stdout: &stdout, stderr: &stderr, grace: 500 * time.Millisecond,
	})
	if status != 0 || err != nil {
		t.Fatalf("run = (%d, %v), want (0, nil)", status, err)
	}
	if !strings.Contains(stderr.String(), "WARN: sh exited, and a process it started still held its output open") {
		t.Fatalf("stderr = %q, want the warning", stderr.String())
	}
}

// TestExecRunner_KilledWithAChildLeft_IsNotHeldByIt holds a program with no
// grace that is killed when its context ends to ending there, when a process
// it started lives on with its output open: the docker CLI runs compose as
// one, and a deadline that waited for it would be none. The context ends once
// the program has named that process, so the test can always end it.
func TestExecRunner_KilledWithAChildLeft_IsNotHeldByIt(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on this host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stdout bytes.Buffer
	t.Cleanup(func() { endLeftChild(t, &stdout) })
	start := time.Now()
	status, err := execRunner{}.run(ctx, command{
		name: "sh", args: []string{"-c", "sleep 20 & echo ready $!; wait; echo late"},
		stdout: io.MultiWriter(&stdout, &cancelOnReady{cancel: cancel}),
	})
	if status == 0 || err != nil {
		t.Fatalf("run = (%d, %v), want a failing status and no error", status, err)
	}
	if took := time.Since(start); took > heldOutputDelay+10*time.Second {
		t.Fatalf("a program killed once it was ready held the run for %v", took)
	}
}

// endLeftChild kills the one process a test's shell left running, which the
// shell named as "ready <pid>" on its standard output, and fails the test
// when it cannot: a child that outlived the test would hold the host's
// processes for as long as it sleeps. The kill is a shell's as well, since
// the number is one that shell gave.
func endLeftChild(t *testing.T, stdout *bytes.Buffer) {
	t.Helper()
	_, rest, _ := strings.Cut(stdout.String(), "ready ")
	pid, _, _ := strings.Cut(rest, "\n")
	if !digits.MatchString(pid) {
		t.Errorf("the shell named no child to end: %q", stdout.String())
		return
	}
	// Not the test's context, which has ended by the time a cleanup runs.
	if out, err := exec.CommandContext(context.Background(), "sh", "-c", "kill -9 "+pid).CombinedOutput(); err != nil { // #nosec G204 -- digits alone, printed by this test's own shell.
		t.Errorf("the child %s the shell left could not be ended: %v: %s", pid, err, out)
	}
}

// cancelOnReady cancels a context the first time the program it is the
// standard output of writes "ready", so a test interrupts the program only
// once it can take the interrupt.
type cancelOnReady struct {
	cancel context.CancelFunc
	once   sync.Once
}

// Write cancels on the first "ready" and keeps nothing.
func (w *cancelOnReady) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("ready")) {
		w.once.Do(w.cancel)
	}
	return len(p), nil
}

// TestExecRunner_InterruptedThenExitsZero_FailsAsInterrupted holds a
// program that exits 0 once it is interrupted, which exec reports as the
// context's end rather than as an exit status, to being reported as a
// failure that says it was interrupted, rather than as one that could not
// be started.
func TestExecRunner_InterruptedThenExitsZero_FailsAsInterrupted(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh on this host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	status, err := execRunner{}.run(ctx, command{
		name: "sh", args: []string{"-c", "trap 'exit 0' INT; echo ready; while :; do sleep 0.1; done"},
		stdout: &cancelOnReady{cancel: cancel}, stderr: &stderr, grace: 10 * time.Second,
	})
	if status == 0 || err != nil {
		t.Fatalf("run = (%d, %v), want a failing status and no error", status, err)
	}
	if !strings.Contains(stderr.String(), "ERROR: sh was interrupted (context canceled)") {
		t.Fatalf("stderr = %q, want the interrupted line", stderr.String())
	}
}

// TestOutput_CapturesStdoutAndHandsTheEnvironment holds output to returning
// what the program wrote and handing it the orchestrator's environment.
func TestOutput_CapturesStdoutAndHandsTheEnvironment(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{stdout: "hello\n", status: 4} })
	to.set("B", "2")
	to.set("A", "1")
	out, status, err := to.output(context.Background(), command{name: "x"})
	if out != "hello\n" || status != 4 || err != nil {
		t.Fatalf("output = (%q, %d, %v)", out, status, err)
	}
	if got := to.runner.calls[0].env; !slices.Equal(got, []string{"A=1", "B=2"}) {
		t.Fatalf("env = %v, want the sorted variables", got)
	}
	if to.succeeds(context.Background(), command{name: "x"}) {
		t.Fatal("succeeds reported a program that exited 4")
	}
}

// TestGetOr_EmptyValue_ReadsAsUnset holds getOr to ${key:-fallback}'s
// reading, where an empty value takes the fallback.
func TestGetOr_EmptyValue_ReadsAsUnset(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	to.set("EMPTY", "")
	to.set("SET", "v")
	if got := to.getOr("EMPTY", "f"); got != "f" {
		t.Fatalf("getOr(EMPTY) = %q", got)
	}
	if got := to.getOr("SET", "f"); got != "v" {
		t.Fatalf("getOr(SET) = %q", got)
	}
	if got := to.getOr("UNSET", "f"); got != "f" {
		t.Fatalf("getOr(UNSET) = %q", got)
	}
}

// errStart is the error a fake program that could not be started returns.
var errStart = errors.New("could not start")
