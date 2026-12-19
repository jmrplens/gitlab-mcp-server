// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// process_unix_test.go holds the POSIX half of the process helpers the npm
// launcher suite reads: whether a process runs, how one is signaled and
// killed by its PID, and how a background process is started out of the
// test's process group. process_windows_test.go answers the same questions
// on Windows.

package scripts

import (
	"errors"
	"os/exec"
	"syscall"
)

// posixSignals reports whether the system delivers POSIX signals, which the
// npm launcher forwards to the server only where it does.
const posixSignals = true

// alive reports whether pid is a process that runs: false for one that is
// gone or waits only to be reaped.
func alive(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return false
	}
	return !ended(pid)
}

// signalPID sends sig to the process pid.
func signalPID(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

// killPID kills the process pid, ignoring one that is already gone.
func killPID(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// detach starts cmd in a session of its own, so a signal sent to the test's
// process group does not reach it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
