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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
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

// stopRuns counts the runs ownLoopback gave an address to.
var stopRuns atomic.Uint32

// ownLoopback is a loopback address no other run of the stop check listens
// on, with port 0. The check asks for a free port and closes it for the
// server to open, and until the server has, anything else that asks for one
// on the same address can be given it: the other tests do, and so do the
// other packages go test runs beside this one. Their server then answers for
// this one, or keeps its port from it. Every address in 127.0.0.0/8 is local
// on Linux, so a run takes one named by its process and its turn, 18 bits and
// six. A process takes 61 turns before it repeats an address, many times what
// one pass over the package takes, and two processes share addresses only
// when their IDs are a multiple of 1<<18 apart. The turn runs from 2 to 62,
// so that no address is 127.0.0.1, where everything else listens, or the
// broadcast one, 127.255.255.255.
func ownLoopback() string {
	host := uint32(os.Getpid())%(1<<18)<<6 | (2 + stopRuns.Add(1)%61) //#nosec G115 -- a process ID is positive and at most 1<<22
	return fmt.Sprintf("127.%d.%d.%d:0", host>>16&0xff, host>>8&0xff, host&0xff)
}

// TestValidateNpm_Install_HandshakesAndStopsUnderNpx runs the install tier
// end to end against stand-ins: the launcher answers the handshake, and in
// both transports a SIGTERM to npx ends the server.
func TestValidateNpm_Install_HandshakesAndStopsUnderNpx(t *testing.T) {
	t.Parallel()

	host := releaseHost(t)
	n, stdout := newNpmRun(t, npmFixture(t))
	n.listen = ownLoopback()
	// The stand-in npx starts whatever server the stand-in npm install laid
	// out, whose path is known once the install ran, so it reads the path
	// from a file the install writes.
	work := t.TempDir()
	pathFile := filepath.Join(work, "server-path")
	n.npx = filepath.Join(work, "npx")
	writeScript(t, n.npx, fakeServerEnv+"=ok \"$(cat '"+pathFile+"')\" \"$@\"\nexit $?\n")
	n.run = func(dir string, _ []string, name string, args ...string) ([]byte, error) {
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
	n.validateNpm(true)
	if len(n.problems) != 0 {
		t.Fatalf("problems %q, want none", n.problems)
	}
	wants := []string{"structural: 7 packages checked", "answered initialize with version 9.8.7", "stop (stdio): SIGTERM to npx ended the server", "stop (http): SIGTERM to npx ended the server"}
	if missing := slices.DeleteFunc(wants, func(want string) bool { return strings.Contains(stdout.String(), want) }); len(missing) > 0 {
		t.Errorf("stdout %q, want it to say %q", stdout.String(), missing)
	}
}

// TestValidateNpm_StopUnderNpx_AServerThatOutlivesNpxIsAProblem covers the
// defect the stop check exists for: a server nothing told to stop, which
// kept its port after npx was gone up to 3.1.0, fails it in both transports.
func TestValidateNpm_StopUnderNpx_AServerThatOutlivesNpxIsAProblem(t *testing.T) {
	t.Parallel()

	n, project, host := stopFixture(t, fakeServerEnv+"=stubborn-ok")
	n.stopLimit = time.Second
	n.stopUnderNpx(project, host)
	wantProblem(t, n.problems, "stop (stdio): the server outlived a SIGTERM to npx by 1s")
	wantProblem(t, n.problems, "stop (http): the server outlived a SIGTERM to npx by 1s")
	wantServerEnded(t, installedServer(project, host))
}

// TestValidateNpm_StopOnce_APortKeptAfterTheServer_IsAProblem covers a server
// that ends while its port still answers, as it would once it had handed the
// socket to a process of its own: the port is what the next start needs, so
// the check names it. The process here is one npx starts beside a server that
// serves nothing, and the test ends it.
//
// The check signals npx as soon as the port answers, and here the port is not
// the server's, so its answering says nothing about the server. Started side
// by side, the server could still be starting when npx was signaled: it then
// took whoever adopted it for its parent, watched a process that never
// changes and outlived the check, which the coverage job saw on 2026-12-24.
// So the port is served only once the server has said it is up, which it does
// after reading its parent: the process that will serve it waits for that
// line on a FIFO.
func TestValidateNpm_StopOnce_APortKeptAfterTheServer_IsAProblem(t *testing.T) {
	t.Parallel()

	n, project, host := stopFixture(t, "")
	server := installedServer(project, host)
	work := t.TempDir()
	keeper, pidFile, up := filepath.Join(work, "keeper"), filepath.Join(work, "pid"), filepath.Join(work, "up")
	copyExecutable(t, keeper)
	if err := syscall.Mkfifo(up, 0o600); err != nil {
		t.Fatal(err)
	}
	writeScript(t, n.npx, "{ read -r line < '"+up+"'; "+fakeServerEnv+"=stubborn-ok exec \""+keeper+"\" \"$@\"; } &\necho $! > '"+pidFile+"'\n"+fakeServerEnv+"=tidy \""+server+"\" > '"+up+"'\nexit $?\n")
	n.stopOnce("http", project, server)
	if pid := pidFrom(t, pidFile); pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if len(n.problems) != 1 || !strings.HasPrefix(n.problems[0], "stop (http): "+strings.TrimSuffix(n.listen, "0")) || !strings.HasSuffix(n.problems[0], " still accepts connections after the server exited") {
		t.Errorf("problems %q, want one naming the port that is still served", n.problems)
	}
	wantServerEnded(t, server)
	wantServerEnded(t, keeper)
}

// pidFrom is the process ID written in file.
func pidFrom(t *testing.T, file string) int {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Errorf("no process ID was written: %v", err)
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Errorf("the process ID reads %q: %v", data, err)
	}
	return pid
}

// TestValidateNpm_StopOnce_AServerThatNeverComesUp_IsAProblem covers the
// start of the check failing: an npx that starts no server and one whose
// server never answers are told apart, with what npx wrote on stderr beside
// the verdict, and neither is left running.
func TestValidateNpm_StopOnce_AServerThatNeverComesUp_IsAProblem(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, env, before, want string
		limit                   time.Duration
	}{
		{name: "npx starts nothing", before: "echo 'npm error code ENOTCACHED' >&2\nexec sleep 60\n", want: "through npx the server never started within 300ms; npx stderr: npm error code ENOTCACHED", limit: 300 * time.Millisecond},
		// Long enough for a loaded host to have started the server, which is
		// what tells this case from the one above.
		{name: "the server says nothing", env: fakeServerEnv + "=silent", want: "through npx the server never answered within 5s; npx stderr:", limit: 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, project, host := stopFixture(t, tc.env)
			if tc.before != "" {
				writeScript(t, n.npx, tc.before)
			}
			n.startLimit = tc.limit
			server := installedServer(project, host)
			n.stopOnce("stdio", project, server)
			if len(n.problems) != 1 || !strings.HasPrefix(n.problems[0], "stop (stdio): "+tc.want) {
				t.Errorf("problems %q, want one saying %q", n.problems, tc.want)
			}
			wantServerEnded(t, server)
		})
	}
}

// TestValidateNpm_StopOnce_ARunItCannotSetUp_IsAProblem covers the check
// ending before npx runs: no directory to work in, no address to serve HTTP
// on, and no npx.
func TestValidateNpm_StopOnce_ARunItCannotSetUp_IsAProblem(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, mode, want string
		spoil            func(n *npmValidation, absent string)
	}{
		{name: "no directory to work in", mode: "stdio", want: "stop (stdio): ", spoil: func(n *npmValidation, absent string) { n.work = absent }},
		{name: "no address to serve on", mode: "http", want: "stop (http): listen tcp", spoil: func(n *npmValidation, _ string) { n.listen = "127.0.0.1:99999" }},
		{name: "no npx", mode: "stdio", want: "stop (stdio): npx could not be started: ", spoil: func(n *npmValidation, absent string) { n.npx = absent }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, stdout := newNpmRun(t, t.TempDir())
			n.npx = "/bin/false"
			tc.spoil(n, filepath.Join(t.TempDir(), "absent"))
			n.stopOnce(tc.mode, t.TempDir(), "/no/such/server")
			if len(n.problems) != 1 || !strings.HasPrefix(n.problems[0], tc.want) || stdout.Len() != 0 {
				t.Errorf("problems %q, stdout %q; want one saying %q and nothing", n.problems, stdout.String(), tc.want)
			}
		})
	}
}

// TestStopRun_Start_AnOutputFileItCannotMake_StartsNothing covers the two
// files the server's output goes to: with either name taken by a directory
// npx is not started.
func TestStopRun_Start_AnOutputFileItCannotMake_StartsNothing(t *testing.T) {
	t.Parallel()

	for _, taken := range []string{"stdout", "stderr"} {
		t.Run(taken, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, taken), 0o750); err != nil {
				t.Fatal(err)
			}
			run := &stopRun{outPath: filepath.Join(dir, "stdout"), errPath: filepath.Join(dir, "stderr")}
			npx, exited, err := run.start("/bin/true", dir)
			if npx != nil || exited != nil || !errors.Is(err, syscall.EISDIR) {
				t.Errorf("start = %v, %v; want nothing started and the directory reported", npx, err)
			}
		})
	}
}

// TestOpenFIFO_APathThatIsTaken_IsRefused verifies that the stdin the check
// holds open is a FIFO it made, never a file already there.
func TestOpenFIFO_APathThatIsTaken_IsRefused(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if fifo, err := openFIFO(path); fifo != nil || !errors.Is(err, syscall.EEXIST) {
		t.Errorf("openFIFO = %v, %v; want the path reported taken", fifo, err)
	}
}

// TestStopRun_Answered_OverStdio_ReadsThisServersAnswer verifies what counts
// as the server being up in stdio mode: the answer to the initialize request,
// naming the version under validation, and not one half of it.
func TestStopRun_Answered_OverStdio_ReadsThisServersAnswer(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, printed string
		want          bool
	}{
		{name: "nothing yet"},
		{name: "another version", printed: `{"id":1,"result":{"serverInfo":{"version":"1.0.0"}}}`},
		{name: "another id", printed: `{"id":2,"result":{"serverInfo":{"version":"9.8.7"}}}`},
		{name: "the answer", printed: `{"id":1,"result":{"serverInfo":{"version":"9.8.7"}}}`, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			run := &stopRun{mode: "stdio", outPath: filepath.Join(t.TempDir(), "stdout")}
			if err := os.WriteFile(run.outPath, []byte(tc.printed), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := run.answered("9.8.7"); got != tc.want {
				t.Errorf("answered over %q = %t, want %t", tc.printed, got, tc.want)
			}
		})
	}
}

// TestHealthy_OnlyA200_IsHealthy covers each way /health can fail to say the
// server is up. The check polls it while the server starts, so whether a poll
// lands before the port is open is a matter of timing, and an address that
// hangs up is asked for here instead of left to it.
func TestHealthy_OnlyA200_IsHealthy(t *testing.T) {
	t.Parallel()

	serve := func(status int) string {
		mux := http.NewServeMux()
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		server := httptest.NewServer(mux)
		t.Cleanup(server.Close)
		return server.Listener.Addr().String()
	}
	for _, tc := range []struct {
		name, address string
		want          bool
	}{
		{name: "answers 200", address: serve(http.StatusOK), want: true},
		{name: "answers 503", address: serve(http.StatusServiceUnavailable)},
		{name: "hangs up", address: strings.TrimPrefix(netfixture.DeadEndpoint(t), "http://")},
		{name: "is no address", address: "%zz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := healthy(tc.address); got != tc.want {
				t.Errorf("healthy(%s) = %t, want %t", tc.address, got, tc.want)
			}
		})
	}
}

// TestRefuses_APortStillHeld_DoesNotRefuse covers the answer the check fails
// a release on: something still accepts connections where the server did.
func TestRefuses_APortStillHeld_DoesNotRefuse(t *testing.T) {
	t.Parallel()

	if address := strings.TrimPrefix(netfixture.DeadEndpoint(t), "http://"); refuses(address) {
		t.Errorf("refuses(%s) = true although a listener holds the port", address)
	}
}

// TestParseProcStat_AnyCommandName_IsReadPast covers the stat line: a command
// name holding a space and a parenthesis, and lines with no state and parent
// to read.
func TestParseProcStat_AnyCommandName_IsReadPast(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, line, state string
		ppid              int
		ok                bool
	}{
		{name: "a plain name", line: "42 (npx) S 7 42 42 0", state: "S", ppid: 7, ok: true},
		{name: "nothing after the parent", line: "42 (npx) S 7", state: "S", ppid: 7, ok: true},
		{name: "a name with a parenthesis and a space", line: "42 (a) R 1) Z 7 42", state: "Z", ppid: 7, ok: true},
		{name: "nothing after the name", line: "42 (npx)"},
		{name: "a state and no parent", line: "42 (npx) S"},
		{name: "a parent that is no number", line: "42 (npx) S x 42", state: "S"},
		{name: "an empty line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if state, ppid, ok := parseProcStat(tc.line); state != tc.state || ppid != tc.ppid || ok != tc.ok {
				t.Errorf("parseProcStat = %q, %d, %t; want %q, %d, %t", state, ppid, ok, tc.state, tc.ppid, tc.ok)
			}
		})
	}
}

// TestServerUnder_ADescendant_IsFoundUnderItsAncestorsAlone verifies that a
// server started two shells below npx, as npm starts it through sh -c, is
// found under npx, and that the same process is not found under one that is
// no ancestor of it.
func TestServerUnder_ADescendant_IsFoundUnderItsAncestorsAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	server, inner, outer := filepath.Join(dir, "server"), filepath.Join(dir, "inner"), filepath.Join(dir, "outer")
	copyExecutable(t, server)
	writeScript(t, inner, fakeServerEnv+"=silent \""+server+"\"\nexit $?\n")
	writeScript(t, outer, "\""+inner+"\"\nexit $?\n")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), outer)
	cmd.Stdin = reader
	err = startCmd(cmd)
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	found := until(func() bool { return serverUnder(cmd.Process.Pid, server) != 0 }, 30*time.Second, 20*time.Millisecond)
	if !found {
		t.Errorf("no process running %s was found below %d", server, cmd.Process.Pid)
	}
	if pid := serverUnder(1<<30, server); pid != 0 {
		t.Errorf("serverUnder found %d below a process that does not exist", pid)
	}
	// The end of its input is what tells the stand-in server to go, and both
	// shells after it.
	_ = writer.Close()
	if waitErr := cmd.Wait(); waitErr != nil {
		t.Errorf("the chain exited with %v", waitErr)
	}
}

// wantServerEnded fails the test when a process still runs exe a while after
// the check that started it returned: the check kills what it leaves, and
// the kernel takes a moment to end it.
func wantServerEnded(t *testing.T, exe string) {
	t.Helper()
	if !until(func() bool { return !serverRunning(exe) }, 10*time.Second, 20*time.Millisecond) {
		t.Errorf("the check left %s running", exe)
	}
}

// installedServer is where npm installs the server's binary for host below
// project.
func installedServer(project string, host releasePlatform) string {
	return filepath.Join(project, "node_modules", npmScope, "gitlab-mcp-server-"+host.npmKey, binaryName)
}

// stopFixture returns a run of validate-npm, a project with the stand-in
// server installed in it, and an npx that starts that server through a shell
// with the environment variable env, name and value, set.
func stopFixture(t *testing.T, env string) (n *npmValidation, project string, host releasePlatform) {
	t.Helper()
	host = releaseHost(t)
	n, _ = newNpmRun(t, t.TempDir())
	n.listen = ownLoopback()
	project = t.TempDir()
	server := installedServer(project, host)
	copyExecutable(t, server)
	n.npx = filepath.Join(t.TempDir(), "npx")
	writeScript(t, n.npx, env+" \""+server+"\" \"$@\"\nexit $?\n")
	return n, project, host
}

// serverRunning reports whether any process still runs exe.
func serverRunning(exe string) bool {
	entries, _ := os.ReadDir(procDir)
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			return false
		}
		target, err := os.Readlink(filepath.Join(procDir, entry.Name(), "exe"))
		return err == nil && target == exe && alive(pid)
	})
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

	n, project, host := stopFixture(t, lingeringServerEnv+"=1")
	var stdout bytes.Buffer
	n.stdout = &stdout
	n.stopUnderNpx(project, host)
	if len(n.problems) != 0 {
		t.Errorf("problems %q, want none", n.problems)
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

	host := releaseHost(t)
	for _, tc := range []struct {
		name    string
		install func(t *testing.T, dir string) error
		want    string
	}{
		{name: "the install fails", install: func(*testing.T, string) error { return errors.New("E404") }, want: "npm install failed"},
		{name: "nothing installed", install: func(*testing.T, string) error { return nil }, want: "npm installed nothing"},
		{name: "the launcher not installed", install: func(t *testing.T, dir string) error {
			t.Helper()
			writeFile(t, filepath.Join(dir, "node_modules", npmScope, "gitlab-mcp-server-"+host.npmKey), "package.json", []byte("{}"))
			return nil
		}, want: `holds ["gitlab-mcp-server-` + host.npmKey + `"]`},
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

			n, _ := newNpmRun(t, npmFixture(t))
			n.run = func(dir string, _ []string, _ string, _ ...string) ([]byte, error) { return nil, tc.install(t, dir) }
			n.npx = filepath.Join(t.TempDir(), "no-npx")
			n.install()
			wantProblem(t, n.problems, tc.want)
		})
	}
}

// TestStopRun_Start_OverHTTP_GivesNpxAStdin verifies that npx starts with a
// stdin of its own in HTTP mode, where the check has none to give it: an
// empty one, as a supervisor gives, rather than descriptor 0 closed, which
// the first file or socket the server opened would then take.
func TestStopRun_Start_OverHTTP_GivesNpxAStdin(t *testing.T) {
	t.Parallel()

	n, _ := newNpmRun(t, t.TempDir())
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
