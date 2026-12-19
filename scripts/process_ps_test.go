// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix && !linux

// process_ps_test.go tells a process that has ended from one that runs
// where no /proc keeps a stat file, which is macOS, by asking ps(1) for its
// state.

package scripts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ended reports whether pid, which the signal probe in alive found, has
// ended since, as ps answers for it within five seconds.
func ended(pid int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return endedByPS(ctx, exec.CommandContext(ctx, "ps", "-o", "stat=", "-p", strconv.Itoa(pid))) //nolint:gosec // G204: ps with a PID this test read from its own stand-in
}

// endedByPS runs ps, a command of ctx that prints the state of one process,
// and reports whether its answer is that the process has ended: it is a
// zombie, which ps prints with a state starting Z, or it has been reaped,
// which ps answers by exiting 1 and printing nothing on either stream. A ps
// that could not be run, that ctx killed before it answered or that failed
// any other way says nothing about the process, so the probe's answer stands.
func endedByPS(ctx context.Context, ps *exec.Cmd) bool {
	out, err := ps.Output()
	state := strings.TrimSpace(string(out))
	if err == nil {
		return strings.HasPrefix(state, "Z")
	}
	var exitErr *exec.ExitError
	return ctx.Err() == nil && errors.As(err, &exitErr) &&
		exitErr.ExitCode() == 1 && state == "" && len(exitErr.Stderr) == 0
}

// TestEndedByPS_EachWayPSCanAnswer_IsRead holds the reading of ps to its
// answer for each way ps can end, a shell printing and exiting as ps would.
func TestEndedByPS_EachWayPSCanAnswer_IsRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		program string
		script  string
		timeout time.Duration
		want    bool
	}{
		{name: "a zombie has ended", script: "echo Z+", want: true},
		{name: "a process ps does not find has ended", script: "exit 1", want: true},
		{name: "a sleeping process runs", script: "echo S+"},
		{name: "a ps killed by its timeout says nothing", script: "exec sleep 60", timeout: 200 * time.Millisecond},
		{name: "a ps that refuses its arguments says nothing", script: "echo 'ps: illegal option' >&2; exit 1"},
		{name: "a ps that fails with another status says nothing", script: "exit 2"},
		{name: "a ps that cannot be run says nothing", program: "/nonexistent/ps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.timeout)
				defer cancel()
			}
			program := "/bin/sh"
			if tc.program != "" {
				program = tc.program
			}
			if got := endedByPS(ctx, exec.CommandContext(ctx, program, "-c", tc.script)); got != tc.want { //nolint:gosec // G204: the script is one of the table's
				t.Errorf("endedByPS = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestEnded_RunningZombieAndReapedProcess_AreToldApart holds the status and
// output endedByPS reads to what this system's own ps answers for this
// process, for a child that has ended and waits to be reaped, and for that
// child once it has been.
func TestEnded_RunningZombieAndReapedProcess_AreToldApart(t *testing.T) {
	if ended(os.Getpid()) {
		t.Error("this process reads as ended")
	}
	child := exec.Command("/bin/sh", "-c", "exit 0") //nolint:noctx // it ends at once, and a context would add nothing
	if err := child.Start(); err != nil {
		t.Fatalf("starting the child: %v", err)
	}
	if !waitFor(npmSoon, func() bool { return ended(child.Process.Pid) }) {
		t.Error("a child that waits to be reaped reads as running")
	}
	if err := child.Wait(); err != nil {
		t.Fatalf("reaping the child: %v", err)
	}
	if !ended(child.Process.Pid) {
		t.Error("a child that was reaped reads as running")
	}
}
