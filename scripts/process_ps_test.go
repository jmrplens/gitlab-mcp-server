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
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ended reports whether pid, which the signal probe in alive found, has
// ended since: it is a zombie, which ps prints with a state starting Z, or
// it has been reaped, which ps answers by printing nothing and exiting 1. A
// ps that cannot be run at all leaves the probe's answer standing.
func ended(pid int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // G204: ps with a PID this test read from its own stand-in
	state := strings.TrimSpace(string(out))
	if err != nil && state == "" {
		var exitErr *exec.ExitError
		return errors.As(err, &exitErr)
	}
	return strings.HasPrefix(state, "Z")
}
