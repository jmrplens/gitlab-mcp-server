// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// process_windows_test.go holds the Windows half of the process helpers the
// npm launcher suite reads, answering what process_unix_test.go answers on
// a POSIX system. Windows has no POSIX signals, so signalPID refuses every
// signal and the cases that send one skip here, naming why.

package scripts

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// posixSignals reports whether the system delivers POSIX signals, which the
// npm launcher forwards to the server only where it does.
const posixSignals = false

// The access right and exit code alive reads a process by. syscall names
// neither: PROCESS_QUERY_LIMITED_INFORMATION is the right any process may be
// opened with by the same user, and STILL_ACTIVE is what GetExitCodeProcess
// reports for one that has not ended.
const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

// alive reports whether pid is a process that runs. A process that has
// ended keeps an object while a handle to it is open, so it is asked for its
// exit code rather than whether it can be opened.
func alive(pid int) bool {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid)) //nolint:gosec // G115: a PID the stand-in read from its own process fits in a DWORD
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	var code uint32
	if err = syscall.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}

// signalPID refuses every signal: Windows delivers none of them.
func signalPID(int, syscall.Signal) error {
	return errors.New("windows delivers no POSIX signals")
}

// killPID ends the process pid, ignoring one that is already gone.
func killPID(pid int) {
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
}

// detach starts cmd in a process group of its own, so a console Ctrl+C the
// test receives does not reach it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
