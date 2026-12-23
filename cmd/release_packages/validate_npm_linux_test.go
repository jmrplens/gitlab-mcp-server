// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// validate_npm_linux_test.go drives the install tier of validate-npm, the
// handshake through the launcher and the stop check under npx, with a
// stand-in for npm install that lays out what npm would and a stand-in npx
// that starts the installed server as a child of a shell, as npm runs the
// launcher through sh -c. The server is this test binary acting as the
// stand-in MCP server, which ends when its parent changes, the launcher's
// own parent watch.
package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// lingeringServerEnv makes this test binary a stand-in server whose first
// thread exits before the rest of it. Once its parent changes, the thread
// the process started with exits alone, and /proc/PID/stat, which shows that
// thread's state, reads Z; another thread keeps the descriptors every thread
// shares, the listening socket among them, for lingerFor, and then the whole
// process exits. Any multithreaded process passes through that state on its
// way out, for as long as its last thread takes to finish: the descriptors
// are closed only when the last thread exits, after it has torn down the
// address space, which for a binary built with -race carries the detector's
// shadow memory. The stand-in holds that moment open long enough to look at.
const lingeringServerEnv = "RELEASE_PACKAGES_LINGERING_SERVER"

// lingerFor is how long the lingering stand-in outlives its first thread.
const lingerFor = time.Second

// init turns this test binary into the lingering stand-in when the
// environment asks for it. It runs before any test, and in that process it
// never returns: the main goroutine runs on the process's first thread while
// the package initializes, which is the thread that has to exit first.
func init() {
	if os.Getenv(lingeringServerEnv) == "" {
		return
	}
	runtime.LockOSThread()
	// Read before the server can answer: the stop check signals npx once it
	// has, and a parent read after that could already be the adopter's.
	parent := os.Getppid()
	if addr := httpAddr(os.Args); addr != "" {
		go fakeHTTPServer(addr)
	} else {
		go fakeServer("ok", os.Stdin, os.Stdout)
	}
	for os.Getppid() == parent {
		time.Sleep(50 * time.Millisecond)
	}
	go func() {
		time.Sleep(lingerFor)
		os.Exit(0)
	}()
	// exit(2), not the exit_group(2) of os.Exit: this thread ends alone.
	_, _, _ = syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0)
}

// writeScript writes an executable shell script, for the stand-in npm and
// npx these Linux cases need: npm runs the launcher through sh -c, which
// the script reproduces. A stand-in that runs on every system is written by
// writeStandIn.
func writeScript(t *testing.T, file, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeExecutable(file, []byte("#!/bin/sh\n"+body)); err != nil {
		t.Fatal(err)
	}
}

// copyExecutable copies this test binary to file, so a process running it
// is told apart by its executable.
func copyExecutable(t *testing.T, file string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(file), 0o750); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	if writeErr := writeExecutable(file, data); writeErr != nil {
		t.Fatal(writeErr)
	}
}

// TestValidateNpm_Install_HandshakesAndStopsUnderNpx runs the install tier
// end to end against stand-ins: the launcher answers the handshake, and in
// both transports a SIGTERM to npx ends the server.
func TestValidateNpm_Install_HandshakesAndStopsUnderNpx(t *testing.T) {
	t.Parallel()

	host, ok := hostPlatform()
	if !ok {
		t.Skip("no release platform for this host")
	}
	root := npmFixture(t)
	work := t.TempDir()
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-npm", root, "9.8.7", testFloor, &stdout, &stderr)
	// The stand-in npx starts whatever server the stand-in npm install laid
	// out, whose path is known once the install ran, so it reads the path
	// from a file the install writes.
	pathFile := filepath.Join(work, "server-path")
	v.npx = filepath.Join(work, "npx")
	writeScript(t, v.npx, fakeServerEnv+"=ok \"$(cat '"+pathFile+"')\" \"$@\"\nexit $?\n")
	v.run = func(dir string, _ []string, name string, args ...string) ([]byte, error) {
		if name != "npm" || args[0] != "install" {
			return nil, errors.New("unexpected " + name)
		}
		modules := filepath.Join(dir, "node_modules")
		server := filepath.Join(modules, npmScope, "gitlab-mcp-server-"+host.npmKey, binaryName)
		copyExecutable(t, server)
		writeFile(t, filepath.Join(modules, npmScope, "gitlab-mcp-server"), "package.json", []byte("{}"))
		writeScript(t, filepath.Join(modules, ".bin", binaryName), fakeServerEnv+"=ok exec \""+server+"\" \"$@\"\n")
		writeFile(t, work, "server-path", []byte(server))
		return nil, nil
	}
	n := &npmValidation{validation: v, packages: filepath.Join(root, npmPackageDir), main: filepath.Join(root, npmMainDir), work: work, pack: fakePack}
	n.install()
	if len(v.problems) != 0 {
		t.Fatalf("problems %q, want none", v.problems)
	}
	wants := []string{"answered initialize with version 9.8.7", "stop (stdio): SIGTERM to npx ended the server", "stop (http): SIGTERM to npx ended the server"}
	if missing := slices.DeleteFunc(wants, func(want string) bool { return strings.Contains(stdout.String(), want) }); len(missing) > 0 {
		t.Errorf("stdout %q, want it to say %q", stdout.String(), missing)
	}
}

// TestValidateNpm_StopUnderNpx_AServerThatOutlivesNpxIsAProblem covers the
// defect the stop check exists for: a server nothing told to stop, which
// kept its port after npx was gone up to 3.1.0, fails it in both transports.
func TestValidateNpm_StopUnderNpx_AServerThatOutlivesNpxIsAProblem(t *testing.T) {
	t.Parallel()

	host, ok := hostPlatform()
	if !ok {
		t.Skip("no release platform for this host")
	}
	project, work := t.TempDir(), t.TempDir()
	server := filepath.Join(project, "node_modules", npmScope, "gitlab-mcp-server-"+host.npmKey, binaryName)
	copyExecutable(t, server)
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-npm", t.TempDir(), "9.8.7", testFloor, &stdout, &stderr)
	v.npx = filepath.Join(work, "npx")
	writeScript(t, v.npx, fakeServerEnv+"=stubborn-ok \""+server+"\" \"$@\"\nexit $?\n")
	n := &npmValidation{validation: v, work: work}
	n.stopUnderNpx(project, host)
	wantProblem(t, v.problems, "stop (stdio): the server outlived a SIGTERM to npx")
	wantProblem(t, v.problems, "stop (http): the server outlived a SIGTERM to npx")
}

// stopTook matches the line the stop check prints for a transport that
// passed, with the time the server took to end.
var stopTook = regexp.MustCompile(`stop \((\w+)\): SIGTERM to npx ended the server in (\S+)`)

// TestValidateNpm_StopUnderNpx_WaitsForTheLastThreadOfTheServer covers a
// server whose first thread is already a zombie while another thread still
// holds its port. The stop check took the zombie state for the end of the
// process and dialed the port while it was still open, which the race job
// saw on 2026-12-07 and 2026-12-22. It must wait for the last thread, so it
// passes in both transports, and the time it reports is not shorter than the
// stand-in's last thread lived.
func TestValidateNpm_StopUnderNpx_WaitsForTheLastThreadOfTheServer(t *testing.T) {
	t.Parallel()

	host, ok := hostPlatform()
	if !ok {
		t.Skip("no release platform for this host")
	}
	project, work := t.TempDir(), t.TempDir()
	server := filepath.Join(project, "node_modules", npmScope, "gitlab-mcp-server-"+host.npmKey, binaryName)
	copyExecutable(t, server)
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-npm", t.TempDir(), "9.8.7", testFloor, &stdout, &stderr)
	v.npx = filepath.Join(work, "npx")
	writeScript(t, v.npx, lingeringServerEnv+"=1 \""+server+"\" \"$@\"\nexit $?\n")
	n := &npmValidation{validation: v, work: work}
	n.stopUnderNpx(project, host)
	if len(v.problems) != 0 {
		t.Errorf("problems %q, want none", v.problems)
	}
	reported := map[string]time.Duration{}
	for _, match := range stopTook.FindAllStringSubmatch(stdout.String(), -1) {
		took, err := time.ParseDuration(match[2])
		if err != nil {
			t.Errorf("stop (%s) reported the time %q: %v", match[1], match[2], err)
			continue
		}
		reported[match[1]] = took
	}
	for _, mode := range []string{"stdio", "http"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			took, found := reported[mode]
			if !found {
				t.Fatalf("stdout %q, want a time for stop (%s)", stdout.String(), mode)
			}
			if took < lingerFor {
				t.Errorf("stop (%s) ended the server in %s, before its last thread did (%s after its first)", mode, took, lingerFor)
			}
		})
	}
}

// TestAlive_ExitedChildAwaitingReap_ReadsAsGone covers a process that has
// exited as a whole and waits only to be reaped, which is all an orphan may
// be left as in a container whose first process does not reap: its one
// thread is a zombie and nothing of it runs.
func TestAlive_ExitedChildAwaitingReap_ReadsAsGone(t *testing.T) {
	t.Parallel()

	child := exec.CommandContext(context.Background(), "/bin/sh", "-c", "exit 0")
	if err := startCmd(child); err != nil {
		t.Fatal(err)
	}
	pid := child.Process.Pid
	zombie := until(func() bool {
		state, _, _ := procStat(pid)
		return state == "Z"
	}, 10*time.Second, 10*time.Millisecond)
	if !zombie {
		t.Errorf("process %d never became a zombie", pid)
	} else if alive(pid) {
		t.Errorf("alive(%d) = true for a process that exited and was not reaped", pid)
	}
	if err := child.Wait(); err != nil {
		t.Errorf("the child exited with %v", err)
	}
	if alive(pid) {
		t.Errorf("alive(%d) = true after the process was reaped", pid)
	}
}

// TestValidateNpm_Install_ReportsWhatGoesWrong covers an install that
// fails, one that leaves a package for another platform, and a stop check
// whose server never starts.
func TestValidateNpm_Install_ReportsWhatGoesWrong(t *testing.T) {
	t.Parallel()

	if _, ok := hostPlatform(); !ok {
		t.Skip("no release platform for this host")
	}
	for _, tc := range []struct {
		name    string
		install func(t *testing.T, dir string) error
		want    string
	}{
		{name: "the install fails", install: func(*testing.T, string) error { return errors.New("E404") }, want: "npm install failed"},
		{name: "nothing installed", install: func(*testing.T, string) error { return nil }, want: "npm installed nothing"},
		{name: "another platform installed", install: func(t *testing.T, dir string) error {
			t.Helper()
			scope := filepath.Join(dir, "node_modules", npmScope)
			writeFile(t, filepath.Join(scope, "gitlab-mcp-server"), "package.json", []byte("{}"))
			writeFile(t, filepath.Join(scope, "gitlab-mcp-server-other"), "package.json", []byte("{}"))
			return nil
		}, want: "a package for another platform was installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := npmFixture(t)
			var stdout, stderr bytes.Buffer
			v := newValidation("validate-npm", root, "9.8.7", testFloor, &stdout, &stderr)
			v.run = func(dir string, _ []string, _ string, _ ...string) ([]byte, error) { return nil, tc.install(t, dir) }
			v.npx = filepath.Join(t.TempDir(), "no-npx")
			n := &npmValidation{validation: v, packages: filepath.Join(root, npmPackageDir), main: filepath.Join(root, npmMainDir), work: t.TempDir(), pack: fakePack}
			n.install()
			wantProblem(t, v.problems, tc.want)
		})
	}
}

// TestStopRun_Start_OverHTTP_GivesNpxAStdin verifies that npx starts with a
// stdin of its own in HTTP mode, where the check has none to give it: an
// empty one, as a supervisor gives, rather than descriptor 0 closed, which
// the first file or socket the server opened would then take.
func TestStopRun_Start_OverHTTP_GivesNpxAStdin(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	n := &npmValidation{validation: newValidation("validate-npm", t.TempDir(), "9.8.7", testFloor, &stdout, &stderr), work: t.TempDir()}
	run, err := n.prepareStop("http")
	if err != nil {
		t.Fatal(err)
	}
	npx := filepath.Join(t.TempDir(), "npx")
	writeScript(t, npx, "readlink /proc/$$/fd/0 || echo closed\n")
	_, exited, err := run.start(npx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	<-exited
	if printed, readErr := os.ReadFile(run.outPath); readErr != nil || string(printed) != "/dev/null\n" {
		t.Errorf("npx started with stdin %q (%v), want /dev/null", printed, readErr)
	}
}

// TestProcStat_ReadsTheRunningProcess covers the /proc readers over this
// process: its state and parent, and none for a process that is not there.
func TestProcStat_ReadsTheRunningProcess(t *testing.T) {
	t.Parallel()

	state, ppid, ok := procStat(os.Getpid())
	if !ok || ppid != os.Getppid() || state == "" {
		t.Errorf("procStat(self) = %q, %d, %t, want a state and parent %d", state, ppid, ok, os.Getppid())
	}
	if !alive(os.Getpid()) {
		t.Error("alive(self) = false")
	}
	if _, _, found := procStat(1 << 30); found || alive(1<<30) {
		t.Error("a process that does not exist reads as there")
	}
	if pid := serverUnder(os.Getpid(), "/no/such/executable"); pid != 0 {
		t.Errorf("serverUnder found %d for an executable nothing runs", pid)
	}
}
