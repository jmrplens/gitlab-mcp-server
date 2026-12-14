// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// harness_unix_test.go holds the helpers only the POSIX suites read: the
// /bin/sh wrapper that makes the test binary play a stand-in, the
// environment a program is run with and nothing else,
// and the tools those suites reach for under a different name on Linux and
// macOS. Windows has none of them to offer, and its suites make stand-ins
// with copyStandin instead.

package scripts

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
)

// standinScript is the wrapper that makes the test binary play role, with
// config handed to it: a shell that replaces itself with the binary, so the
// process the program under test started is the stand-in, with the
// environment and standard input it was given.
func standinScript(t *testing.T, role, config string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("finding the test binary: %v", err)
	}
	return standinWrapper(self, role, config)
}

// standinWrapper is standinScript for a stand-in that writes another one, and
// so names the binary it already runs as.
func standinWrapper(self, role, config string) string {
	return fmt.Sprintf("#!/bin/sh\nexec %s %s %s %s \"$@\"\n",
		shellQuote(self), standinArg, shellQuote(role), shellQuote(config))
}

// writeStandin writes the wrapper of role at path.
func writeStandin(t *testing.T, path, role, config string) {
	t.Helper()
	writeFile(t, path, standinScript(t, role, config), 0o755)
}

// pairs returns set as KEY=VALUE pairs in a fixed order, for a program run
// with that environment and nothing else.
func pairs(set map[string]string) []string {
	out := make([]string, 0, len(set))
	for _, name := range slices.Sorted(maps.Keys(set)) {
		out = append(out, name+"="+set[name])
	}
	return out
}

// requireShellcheck returns the path of shellcheck for a case that lints a
// script, on Linux alone: the lint reads the script's text, which is the
// same on every system, and the Linux runner carries shellcheck, so running
// it again on macOS would only add a tool that runner lacks.
func requireShellcheck(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("shellcheck reads the script's text, which the Linux leg already lints")
	}
	return requireTool(t, "shellcheck")
}

// requireSHA256 fails or skips the case, as requireTool does, unless the
// machine has a tool the scripts compute SHA-256 with: sha256sum, as Linux
// carries it, or shasum, as macOS does.
func requireSHA256(t *testing.T) {
	t.Helper()
	for _, name := range []string{"sha256sum", "shasum"} {
		if _, err := exec.LookPath(name); err == nil {
			return
		}
	}
	requireTool(t, "sha256sum")
}
