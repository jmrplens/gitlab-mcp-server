// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// harness_test.go holds what every suite of the package shares: the
// repository root the programs are read from, the stand-in dispatch TestMain
// runs instead of the tests when a wrapper names a role, and the helpers that
// write stand-ins and run a program and read how it ended.

package scripts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/build"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// standinArg is the first argument a stand-in wrapper hands the test binary,
// which no flag of go test's can be.
const standinArg = "__scripts_standin__"

// standins are the roles the test binary can play, each registered by the
// suite that uses it. A role is handed the configuration its wrapper was
// written with and the arguments the program under test gave the stand-in,
// and returns the exit status.
var standins = map[string]func(config string, args []string) int{}

// TestMain runs a stand-in's role when a wrapper started the test binary as
// one, and the tests otherwise.
func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == standinArg {
		role, ok := standins[os.Args[2]]
		if !ok {
			fmt.Fprintf(os.Stderr, "stand-in: unknown role %s\n", os.Args[2])
			os.Exit(1)
		}
		os.Exit(role(os.Args[3], os.Args[4:]))
	}
	os.Exit(m.Run())
}

// TestHarness_EveryTestFile_IsBuiltOnLinux fails on a test file of this
// package that go test leaves out on Linux. Go reads the segment of a file
// name before _test.go as a build constraint when it names an operating
// system or an architecture, so the npm launcher's suite, once named after
// cli.js as npm_cli_js_test.go, was built for GOOS=js alone and, with its
// linux constraint, on no platform at all: its tests never ran, and go vet
// and golangci-lint skipped it too. Both architectures the runners and the
// release binaries use are asked, so a name ending in one of them is caught
// on the other's runner as well.
func TestHarness_EveryTestFile_IsBuiltOnLinux(t *testing.T) {
	names, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("listing the test files: %v", err)
	}
	if !slices.Contains(names, "harness_test.go") {
		t.Fatalf("the test files listed, %v, leave out harness_test.go, so the test is not running in scripts/", names)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			ctx := build.Default
			ctx.GOOS = "linux"
			ctx.GOARCH = arch
			var ignored []string
			for _, name := range names {
				built, matchErr := ctx.MatchFile(".", name)
				if matchErr != nil {
					t.Fatalf("reading the build constraints of %s: %v", name, matchErr)
				}
				if !built {
					ignored = append(ignored, name)
				}
			}
			if len(ignored) > 0 {
				t.Errorf("go test leaves out %v on linux/%s, so their tests never run; rename each so the segment before _test.go names no GOOS or GOARCH", ignored, arch)
			}
		})
	}
}

// rootPath returns the absolute path of a file of the repository. go test
// runs the package in its own directory, scripts/, so the root is its
// parent.
func rootPath(t *testing.T, parts ...string) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("finding the repository root: %v", err)
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// requireTool returns the path of a tool a case needs. Off CI a missing tool
// skips the case. A skip keeps the job green, so on a runner without the tool
// the case would stop running and nobody would be told; GitHub sets CI on
// every step, and there a missing tool fails the case instead.
func requireTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not installed, and CI must run this case rather than skip it", name)
		}
		t.Skipf("%s is not installed", name)
	}
	return path
}

// writeFile writes content to path with mode, creating its directory.
func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("creating %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil { //nolint:gosec // G703: every path is one the test built below its own t.TempDir
		t.Fatalf("writing %s: %v", path, err)
	}
	// WriteFile leaves an existing file's mode as it was.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("setting the mode of %s: %v", path, err)
	}
}

// readFile returns the content of path, or "" when it does not exist.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

// copyFile copies src to dst with mode.
func copyFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("reading %s: %v", src, err)
	}
	writeFile(t, dst, string(data), mode)
}

// shellQuote quotes s as one word of a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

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

// environ returns the environment of this process with set laid over it and
// every name drop matches removed, as KEY=VALUE pairs in a fixed order.
func environ(set map[string]string, drop func(name string) bool) []string {
	env := map[string]string{}
	for _, pair := range os.Environ() {
		name, value, _ := strings.Cut(pair, "=")
		if drop != nil && drop(name) {
			continue
		}
		env[name] = value
	}
	maps.Copy(env, set)
	out := make([]string, 0, len(env))
	for _, name := range slices.Sorted(maps.Keys(env)) {
		out = append(out, name+"="+env[name])
	}
	return out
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

// result is how one run of a program ended and what it wrote.
type result struct {
	code    int
	signal  syscall.Signal
	stdout  string
	stderr  string
	elapsed time.Duration
}

// output is stdout and stderr together, for a failure message.
func (r result) output() string {
	return r.stdout + r.stderr
}

// invocation is one run of a program: its command line, environment, working
// directory, standard input and the longest it may take.
type invocation struct {
	argv    []string
	env     []string
	dir     string
	stdin   io.Reader
	timeout time.Duration
}

// run runs inv and returns how it ended. A program still running when the
// timeout passes is killed and fails the test.
func run(t *testing.T, inv invocation) result {
	t.Helper()
	timeout := inv.timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, inv.argv[0], inv.argv[1:]...) //nolint:gosec // G204: running the program under test is what the test is for
	cmd.Env = inv.env
	cmd.Dir = inv.dir
	cmd.Stdin = inv.stdin
	// A stand-in left running holds the pipes open; the wait for them ends
	// shortly after the program itself does.
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	started := time.Now()
	err := cmd.Run()
	res := result{stdout: stdout.String(), stderr: stderr.String(), elapsed: time.Since(started)}
	if ctx.Err() != nil {
		t.Fatalf("%s did not end within %s: %s", inv.argv[0], timeout, res.output())
	}
	res.code, res.signal = ending(t, cmd.ProcessState, err)
	return res
}

// ending reads the exit status, or the signal a process died by, from a
// finished command.
func ending(t *testing.T, state *os.ProcessState, err error) (code int, signal syscall.Signal) {
	t.Helper()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("running the program: %v", err)
	}
	if state == nil {
		t.Fatalf("the program never started: %v", err)
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	if ok && status.Signaled() {
		return -1, status.Signal()
	}
	return state.ExitCode(), 0
}

// waitFor polls cond every 20 ms until it holds or timeout passes, and
// reports whether it held.
func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}
