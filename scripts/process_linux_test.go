// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// process_linux_test.go tells a process that has ended from one that runs
// on Linux, by the state /proc/<pid>/stat records for it.

package scripts

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// ended reports whether pid, which the signal probe in alive found, has
// ended since: it waits only to be reaped, or has been, by its /proc stat
// file.
func ended(pid int) bool {
	_, selfErr := os.Stat("/proc/self/stat")
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return !aliveByStat(string(data), err, selfErr == nil)
}

// aliveByStat is alive's answer for a process the signal probe found, given
// what reading its stat file returned and whether this host's /proc keeps
// one at all. The process can be reaped between the probe and the read,
// which removes its /proc entry or answers the read with ESRCH or nothing at
// all; that is a process that is gone. A host whose /proc keeps no
// Linux-style stat file cannot say whether the process is a zombie, so the
// probe's answer stands there.
func aliveByStat(text string, err error, procHasStat bool) bool {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return !procHasStat
	case err != nil:
		return false
	}
	end := strings.LastIndex(text, ")")
	if end < 0 || end+2 >= len(text) {
		return false
	}
	return text[end+2] != 'Z'
}

// TestAliveByStat_EachPointAProcessCanBeReaped_IsAnswered holds alive's
// reading of the stat file to its answer at each point a process can be
// reaped.
func TestAliveByStat_EachPointAProcessCanBeReaped_IsAnswered(t *testing.T) {
	for _, tc := range []struct {
		name        string
		text        string
		err         error
		procHasStat bool
		want        bool
	}{
		{name: "a process reaped after the open is gone", err: syscall.ESRCH, procHasStat: true},
		{name: "a stat file read empty is a process that is gone", procHasStat: true},
		{name: "a zombie is gone", text: "4242 (sh) Z 1 4242", procHasStat: true},
		{name: "a running process is alive", text: "4242 (sh) S 1 4242", procHasStat: true, want: true},
		{name: "a command name holding a parenthesis is read past", text: "4242 (a) b) Z 1 4242", procHasStat: true},
		{name: "a process whose entry is gone is gone", err: os.ErrNotExist, procHasStat: true},
		{name: "a host without stat files keeps the probe's answer", err: os.ErrNotExist, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := aliveByStat(tc.text, tc.err, tc.procHasStat); got != tc.want {
				t.Errorf("aliveByStat = %v, want %v", got, tc.want)
			}
		})
	}
}
