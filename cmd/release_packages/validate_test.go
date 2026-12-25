// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// validate_test.go holds what the three validators share: the fixtures that
// build a release with stand-in binaries the binary checks can read, the
// verified-binaries record, the binary checks themselves, and the MCP
// handshake, driven against this test binary acting as a stand-in server.
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/standin"
)

// fakeServerEnv makes this test binary answer as a stand-in MCP server: its
// value names how it answers.
const fakeServerEnv = "RELEASE_PACKAGES_FAKE_SERVER"

// executableWrites keeps every process start of the test binary apart from
// the write of an executable a test is about to run. The tests run in
// parallel and both write stand-in scripts and start processes, and a child
// forked while a script is open for writing holds that descriptor until it
// execs, close-on-exec notwithstanding, so an exec of the script in that
// window fails with ETXTBSY (golang/go issue 22315). A write holds it
// exclusively from the open to the close, and a start shares it until the
// child has execed, which is when (*exec.Cmd).Start returns.
var executableWrites sync.RWMutex

// startApartFromWrites is startCmd while the tests run: the start waits for
// any executable being written, and no write begins until it has returned.
func startApartFromWrites(cmd *exec.Cmd) error {
	executableWrites.RLock()
	defer executableWrites.RUnlock()
	return cmd.Start()
}

// writeExecutable writes data to file with mode 0700 under the write lock of
// executableWrites, so no process is forked while it is open for writing.
func writeExecutable(file string, data []byte) error {
	executableWrites.Lock()
	defer executableWrites.Unlock()
	return os.WriteFile(file, data, 0o700) //#nosec G306,G703 -- a test's own executable, in its temporary directory
}

// outputOf runs cmd through startCmd and returns its stdout, as
// (*exec.Cmd).Output does, for a test that runs a program of its own.
func outputOf(cmd *exec.Cmd) ([]byte, error) {
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := startCmd(cmd); err != nil {
		return nil, err
	}
	err := cmd.Wait()
	return out.Bytes(), err
}

// init routes every process start through startApartFromWrites, and turns
// the test binary into the stand-in server when the environment asks for
// it, before any test runs.
func init() {
	startCmd = startApartFromWrites
	// A copy written by writeStandIn learns its part from the spec beside
	// it, which sets one of the variables below or names what to print.
	spec, isStandIn := standin.Load()
	if valueName := os.Getenv(fakeProgramEnv); valueName != "" {
		os.Exit(fakeProgram(valueName, os.Args[1:], os.Stdout, os.Stderr))
	}
	if calls := os.Getenv(fakeTapCallsEnv); calls != "" {
		os.Exit(fakeTapTool(calls, standin.Name(), os.Args[1:], os.Stdout, os.Stderr))
	}
	if mode := os.Getenv(fakeServerEnv); mode != "" {
		// A stubborn server answers like ok and outlives its parent, the
		// launcher before 3.1.0.
		if stubborn, found := strings.CutPrefix(mode, "stubborn-"); found {
			mode = stubborn
		} else {
			// Read here and not in the goroutine, which may not have run by
			// the time the server answers: the stop check signals npx once
			// it has, and a parent read after that is already the adopter,
			// which never changes again.
			go exitAfter(os.Getppid())
		}
		if addr := httpAddr(os.Args); addr != "" {
			os.Exit(fakeHTTPServer(addr))
		}
		os.Exit(fakeServer(mode, os.Stdin, os.Stdout))
	}
	if isStandIn {
		os.Exit(spec.Play(standin.Name(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
}

// exitAfter ends the stand-in server when its parent is no longer parent,
// which is what the npm launcher's own parent watch does for the real one.
func exitAfter(parent int) {
	for os.Getppid() == parent {
		time.Sleep(50 * time.Millisecond)
	}
	os.Exit(0)
}

// httpAddr is the address after --http-addr, or "".
func httpAddr(args []string) string {
	for i, arg := range args {
		if arg == "--http-addr" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// fakeHTTPServer answers /health on addr until the process ends.
func fakeHTTPServer(addr string) int {
	server := &http.Server{Addr: addr, ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}
	_ = server.ListenAndServe()
	return 1
}

// fakeServer reads the initialize request and answers it as mode says:
// ok answers with version 9.8.7, stray prints a line that is not JSON-RPC
// after the answer, chatty a blank line and a notification, untagged a JSON
// log line that is not JSON-RPC, oldrpc answers in JSON-RPC 1.0, wrong
// answers another version, garbage prints a line that is not JSON, silent
// prints nothing until its stdin closes, deaf ignores a SIGTERM, says so and
// stays, and tidy takes a moment to end on one, with tidyExit.
func fakeServer(mode string, in io.Reader, out io.Writer) int {
	line, _ := bufioLine(in)
	var request struct {
		ID int `json:"id"`
	}
	_ = json.Unmarshal(line, &request)
	answer := func(version string) {
		fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%d,"result":{"serverInfo":{"name":"gitlab-mcp-server","version":%q}}}`+"\n", request.ID, version)
	}
	switch mode {
	case "ok":
		answer("9.8.7")
	case "stray":
		answer("9.8.7")
		fmt.Fprintln(out, "debug: a print on stdout")
	case "chatty":
		answer("9.8.7")
		fmt.Fprintln(out, "\n"+`{"jsonrpc":"2.0","method":"notifications/message"}`)
	case "untagged":
		answer("9.8.7")
		fmt.Fprintln(out, `{"level":"info","msg":"ready"}`)
	case "oldrpc":
		fmt.Fprintln(out, `{"jsonrpc":"1.0","id":1,"result":{"serverInfo":{"version":"9.8.7"}}}`)
	case "wrong":
		answer("1.0.0")
	case "garbage":
		fmt.Fprintln(out, "starting gitlab-mcp-server")
	case "otherid":
		request.ID++
		answer("9.8.7")
	case "longline":
		answer("9.8.7")
		fmt.Fprintln(out, strings.Repeat("x", 5<<20))
	case "holdpipes":
		// Before the answer: the handshake stops this server
		// handshakeSettle after it, whether the descendant started or not.
		holdPipes()
		answer("9.8.7")
	case "hold":
		// The descendant holdpipes leaves behind: it keeps the stdout and
		// stderr it inherited until the test that started it kills it.
		time.Sleep(time.Minute)
		return 0
	case "deaf":
		signal.Ignore(syscall.SIGTERM)
		fmt.Fprintln(out, "deaf")
		time.Sleep(time.Minute)
		return 0
	case "tidy":
		told := make(chan os.Signal, 1)
		signal.Notify(told, syscall.SIGTERM)
		fmt.Fprintln(out, "tidy")
		<-told
		time.Sleep(200 * time.Millisecond)
		return tidyExit
	case "silent":
	}
	_, _ = io.Copy(io.Discard, in)
	return 0
}

// tidyExit is the exit status of a stand-in server that ended by itself when
// a SIGTERM told it to.
const tidyExit = 7

// holdPipesPIDEnv names the file holdpipes writes its descendant's process
// ID to, so the test can kill it.
const holdPipesPIDEnv = "RELEASE_PACKAGES_HOLD_PIDFILE"

// holdPipes starts this test binary again as a stubborn hold, which inherits
// stdout and stderr and outlives the server, as a process a launcher started
// and did not reap would, and records its process ID.
func holdPipes() {
	cmd := exec.CommandContext(context.Background(), os.Args[0]) //#nosec G204,G702 -- this test binary
	cmd.Env = append(os.Environ(), fakeServerEnv+"=stubborn-hold")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if startCmd(cmd) != nil {
		return
	}
	_ = os.WriteFile(os.Getenv(holdPipesPIDEnv), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600) //#nosec G703 -- a file in the temporary directory of the test that started this stand-in
}

// bufioLine reads one line without buffering past it.
func bufioLine(in io.Reader) ([]byte, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := in.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return line, nil
			}
			line = append(line, b[0])
		}
		if err != nil {
			return line, err
		}
	}
}

// TestHandshake_HoldsTheAnswerToTheVersionAndPureJSONRPC drives the
// handshake against the stand-in server in each way it answers: a correct
// answer passes and is said, and a stray line after it, another version, a
// first line that is not JSON and no answer at all are each a problem.
func TestHandshake_HoldsTheAnswerToTheVersionAndPureJSONRPC(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, want string
	}{
		{mode: "ok"},
		{mode: "chatty"},
		{mode: "stray", want: "stdout carried a line that is not JSON-RPC 2.0"},
		{mode: "untagged", want: `would corrupt the MCP stream: "{\"level\"`},
		{mode: "oldrpc", want: `stdout is not pure JSON-RPC: "{\"jsonrpc\":\"1.0\"`},
		{mode: "wrong", want: `serverInfo.version = "1.0.0", want "9.8.7"`},
		{mode: "garbage", want: "stdout is not pure JSON-RPC"},
		{mode: "otherid", want: "answers id 2, not the initialize request's 1"},
		{mode: "longline", want: "stdout could not be read to its end"},
		{mode: "silent", want: "no answer within 500ms"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			v := newValidation("validate-test", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
			// Only the server that never answers has to sit its limit out, so
			// it alone gets a short one: a loaded host can take longer than
			// that to start any of the others.
			limit := time.Minute
			if tc.mode == "silent" {
				limit = 500 * time.Millisecond
			}
			v.handshake("stand-in", t.TempDir(), []string{fakeServerEnv + "=" + tc.mode}, limit, self)
			if tc.want == "" {
				if len(v.problems) != 0 || !strings.Contains(stdout.String(), "stand-in answered initialize with version 9.8.7") {
					t.Errorf("problems %q, stdout %q, want none and the answer said", v.problems, stdout.String())
				}
				return
			}
			if !slices.ContainsFunc(v.problems, func(p string) bool { return strings.Contains(p, tc.want) }) {
				t.Errorf("problems %q, want one naming %q", v.problems, tc.want)
			}
		})
	}
}

// TestHandshake_ADescendantHoldingThePipes_EndsInAProblem verifies that a
// server which leaves a process holding its stdout and stderr, one a
// launcher started and did not reap, ends the handshake in a problem within
// a bounded time rather than holding the release job until it times out.
func TestHandshake_ADescendantHoldingThePipes_EndsInAProblem(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("the descendant is killed by its process ID, read back on POSIX terms")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "hold.pid")
	t.Cleanup(func() {
		data, readErr := os.ReadFile(pidFile)
		if readErr != nil {
			return
		}
		if pid, atoiErr := strconv.Atoi(string(data)); atoiErr == nil {
			if process, findErr := os.FindProcess(pid); findErr == nil {
				_ = process.Kill()
			}
		}
	})
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-test", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.handshake("stand-in", t.TempDir(), []string{fakeServerEnv + "=holdpipes", holdPipesPIDEnv + "=" + pidFile}, 5*time.Second, self)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Error("the handshake was still waiting 30s after the server was stopped")
		return
	}
	if !slices.ContainsFunc(v.problems, func(p string) bool { return strings.Contains(p, "still open") }) {
		t.Errorf("problems %q, want one saying a pipe was still open", v.problems)
	}
}

// TestHandshake_AProgramThatCannotStart_IsAProblem covers a command that is
// not there.
func TestHandshake_AProgramThatCannotStart_IsAProblem(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	v := newValidation("validate-test", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
	v.handshake("absent", t.TempDir(), nil, time.Second, filepath.Join(t.TempDir(), "no-such-program"))
	if len(v.problems) != 1 || !strings.Contains(v.problems[0], "could not be started") {
		t.Errorf("problems %q, want one saying the program could not be started", v.problems)
	}
}

// TestHandshake_NoPipeToSpare_IsAProblemAndLeaksNone covers a host out of
// descriptors, at the server's stdin and at its stdout: the handshake is a
// problem, nothing is started, and the pipe already open is closed again.
func TestHandshake_NoPipeToSpare_IsAProblemAndLeaksNone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		left int
	}{
		{name: "for its stdin"},
		{name: "for its stdout", left: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			v := newValidation("validate-test", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
			var opened []*os.File
			v.openPipe = func() (r, w *os.File, err error) {
				if len(opened) == 2*tc.left {
					return nil, nil, syscall.EMFILE
				}
				r, w, err = os.Pipe()
				opened = append(opened, r, w)
				return r, w, err
			}
			v.handshake("stand-in", t.TempDir(), nil, time.Second, filepath.Join(t.TempDir(), "never-started"))
			if want := "handshake (stand-in): " + syscall.EMFILE.Error(); len(v.problems) != 1 || v.problems[0] != want {
				t.Errorf("problems %q, want %q alone", v.problems, want)
			}
			for _, file := range opened {
				if err := file.Close(); !errors.Is(err, os.ErrClosed) {
					t.Errorf("closing an end of the pipe again = %v, want it closed already", err)
				}
			}
		})
	}
}

// TestStopCommand_AnyServer_HasEndedOnReturn covers the three servers there
// are to stop: one that already ended, which there is nothing to signal, one
// that ends on a SIGTERM and is given the time to, and one that ignores it,
// which is killed once its grace is over. Windows has no SIGTERM and kills
// whatever still runs at once.
func TestStopCommand_AnyServer_HasEndedOnReturn(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func(t *testing.T, mode string) (*exec.Cmd, *bufio.Reader) {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), self) //#nosec G204 -- this test binary
		cmd.Env = append(os.Environ(), fakeServerEnv+"="+mode)
		out, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			t.Fatal(pipeErr)
		}
		if startErr := startCmd(cmd); startErr != nil {
			t.Fatal(startErr)
		}
		return cmd, bufio.NewReader(out)
	}
	t.Run("ended already", func(t *testing.T) {
		t.Parallel()

		cmd, _ := start(t, "ok")
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Fatal(waitErr)
		}
		stopCommand(cmd, time.Hour)
		if !cmd.ProcessState.Success() {
			t.Errorf("the server ended with %v, want its own exit kept", cmd.ProcessState)
		}
	})
	t.Run("ends by itself", func(t *testing.T) {
		t.Parallel()

		if runtime.GOOS == "windows" {
			t.Skip("Windows has no SIGTERM to end on")
		}
		cmd, out := start(t, "tidy")
		if line, readErr := out.ReadString('\n'); line != "tidy\n" {
			t.Errorf("the server printed %q, %v; want it to say it is tidy", line, readErr)
		}
		stopCommand(cmd, time.Hour)
		if cmd.ProcessState.ExitCode() != tidyExit {
			t.Errorf("the server ended with %v, want its own exit status %d: it was given time to end", cmd.ProcessState, tidyExit)
		}
	})
	t.Run("ignores the signal", func(t *testing.T) {
		t.Parallel()

		cmd, out := start(t, "deaf")
		// It ignores the signal from this line on.
		if line, readErr := out.ReadString('\n'); line != "deaf\n" {
			t.Errorf("the server printed %q, %v; want it to say it is deaf", line, readErr)
		}
		stopCommand(cmd, 100*time.Millisecond)
		if state := cmd.ProcessState; state == nil || runtime.GOOS != "windows" && state.String() != "signal: killed" {
			t.Errorf("the server ended with %v, want it killed", state)
		}
	})
}

// TestRepositoryLicense_Absent_IsAProblem verifies that a checkout without
// the LICENSE every package is compared with fails the run by name, rather
// than each package being compared with nothing.
func TestRepositoryLicense_Absent_IsAProblem(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	v := newValidation("validate-test", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
	if data := v.repositoryLicense(); data != nil {
		t.Errorf("repositoryLicense = %q, want none", data)
	}
	if len(v.problems) != 1 || !strings.HasPrefix(v.problems[0], "the repository's LICENSE could not be read: ") {
		t.Errorf("problems %q, want one naming the LICENSE", v.problems)
	}
}

// TestReadVerified_ARecordThatStays_IsAProblem verifies that a record which
// cannot be taken out of the directory fails the run: the publish step
// uploads what the directory holds, and the record is not a package.
func TestReadVerified_ARecordThatStays_IsAProblem(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir, verifiedManifest, []byte(`{"version":"9.8.7","verified":true,"notices":"n"}`))
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-test", dir, "9.8.7", 1, &stdout, &stderr)
	v.remove = func(string) error { return os.ErrPermission }
	if record := v.readVerified(dir, true); record == nil || record.Version != "9.8.7" {
		t.Errorf("readVerified = %+v, want the record read all the same", record)
	}
	if want := verifiedManifest + " could not be removed: permission denied"; len(v.problems) != 1 || v.problems[0] != want {
		t.Errorf("problems %q, want %q alone", v.problems, want)
	}
}

// TestInstalledPrograms_BySystem_CarryTheSuffixTheHostRunsThemBy covers the
// names the package managers give what they install, on Windows and
// elsewhere, wherever the tests run.
func TestInstalledPrograms_BySystem_CarryTheSuffixTheHostRunsThemBy(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		goos, npm, dotnet, scripts string
	}{
		{goos: "linux", npm: "gitlab-mcp-server", dotnet: "gitlab-mcp-server", scripts: "bin"},
		{goos: "darwin", npm: "gitlab-mcp-server", dotnet: "gitlab-mcp-server", scripts: "bin"},
		{goos: "windows", npm: "gitlab-mcp-server.cmd", dotnet: "gitlab-mcp-server.exe", scripts: "Scripts"},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()

			if got := npmShim(tc.goos); got != tc.npm {
				t.Errorf("npmShim = %q, want %q", got, tc.npm)
			}
			if got := dotnetShim(tc.goos); got != tc.dotnet {
				t.Errorf("dotnetShim = %q, want %q", got, tc.dotnet)
			}
			if got := venvScripts(tc.goos); got != tc.scripts {
				t.Errorf("venvScripts = %q, want %q", got, tc.scripts)
			}
		})
	}
}

// TestInstallTiers_NoTemporaryDirectory_IsReported covers a machine whose
// temporary directory is gone, as TMPDIR or, on Windows, TMP names it: each
// validator that works in one fails saying so and runs nothing. The
// variables are the process's, so the test cannot run in parallel.
func TestInstallTiers_NoTemporaryDirectory_IsReported(t *testing.T) {
	root := t.TempDir()
	absent := filepath.Join(root, "absent")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, absent)
	}
	for _, tc := range installTiers(t) {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			tc.run(root, &stdout, &stderr)
			if !strings.Contains(stderr.String(), absent) || stdout.Len() != 0 {
				t.Errorf("stdout %q, stderr %q; want nothing and the directory named", stdout.String(), stderr.String())
			}
		})
	}
	t.Run("npm", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := runIn(root, []string{"validate-npm", "--version", "9.8.7"}, &stdout, &stderr, noEnv); code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), absent) || stdout.Len() != 0 {
			t.Errorf("stdout %q, stderr %q; want nothing and the directory named", stdout.String(), stderr.String())
		}
	})
}

// TestInstallTiers_NoWorkingDirectory_IsReported covers packages named
// relative to a working directory that is gone, which no path given to pip
// or dotnet could reach.
func TestInstallTiers_NoWorkingDirectory_IsReported(t *testing.T) {
	leaveNoWorkingDirectory(t)
	for _, tc := range installTiers(t) {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			tc.run("dist", &stdout, &stderr)
			if !strings.HasPrefix(stderr.String(), "FAIL: handshake: getwd: ") || stdout.Len() != 0 {
				t.Errorf("stdout %q, stderr %q; want nothing and the working directory reported", stdout.String(), stderr.String())
			}
		})
	}
}

// installTier runs one validator's install tier over the package or
// directory at path.
type installTier struct {
	name string
	run  func(path string, stdout, stderr io.Writer)
}

// installTiers are the install tiers that make their own temporary
// directory, each failing the test if it runs any program.
func installTiers(t *testing.T) []installTier {
	t.Helper()
	validator := func(stdout, stderr io.Writer) *validation {
		v := newValidation("validate-test", "", "9.8.7", testFloor, stdout, stderr)
		v.run = func(_ string, _ []string, name string, _ ...string) ([]byte, error) {
			t.Errorf("the tier started %s", name)
			return nil, errors.New("not run")
		}
		return v
	}
	return []installTier{
		{name: "pypi", run: func(path string, stdout, stderr io.Writer) { validator(stdout, stderr).pypiHandshake(path) }},
		{name: "nuget", run: func(path string, stdout, stderr io.Writer) { validator(stdout, stderr).nugetHandshake(path) }},
	}
}

// TestRunProgram_StartedOrNot_ReturnsTheCombinedOutputAndTheError covers the
// runner the validators drive the package managers with: the program runs in
// dir with env added, its stdout and stderr come back together with its
// exit, and a program that cannot be started is an error with no output.
func TestRunProgram_StartedOrNot_ReturnsTheCombinedOutputAndTheError(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	program := writeStandIn(t, t.TempDir(), "program", standin.Spec{Env: map[string]string{fakeProgramEnv: "RUN_PROGRAM_VALUE"}})
	out, err := runProgram(dir, []string{"RUN_PROGRAM_VALUE=set"}, program)
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 3 {
		t.Errorf("runProgram error = %v, want exit status 3", err)
	}
	if want := "out " + filepath.Base(dir) + " set\nerr\n"; string(out) != want {
		t.Errorf("runProgram output = %q, want %q", out, want)
	}
	out, err = runProgram(dir, nil, filepath.Join(t.TempDir(), "no-such-program"))
	if err == nil || out != nil {
		t.Errorf("runProgram of an absent program = %q, %v, want no output and an error", out, err)
	}
}

// standInBinary is the smallest file of p's format and machine the binary
// checks read, padded with bytes naming the platform so each platform's file
// differs: an ELF header, a thin Mach-O header or a PE stub and file header.
func standInBinary(p releasePlatform, fill string) []byte {
	var data []byte
	switch p.goos() {
	case "linux":
		machine := elf.EM_X86_64
		if p.goarch() == "arm64" {
			machine = elf.EM_AARCH64
		}
		data = make([]byte, 64)
		copy(data, elf.ELFMAG)
		data[elf.EI_CLASS] = byte(elf.ELFCLASS64)
		data[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
		data[elf.EI_VERSION] = byte(elf.EV_CURRENT)
		binary.LittleEndian.PutUint16(data[18:], uint16(machine))
		binary.LittleEndian.PutUint32(data[20:], uint32(elf.EV_CURRENT))
		binary.LittleEndian.PutUint16(data[54:], 56)
	case "darwin":
		cpu := macho.CpuAmd64
		if p.goarch() == "arm64" {
			cpu = macho.CpuArm64
		}
		data = make([]byte, 32)
		binary.LittleEndian.PutUint32(data, macho.Magic64)
		binary.LittleEndian.PutUint32(data[4:], uint32(cpu))
		binary.LittleEndian.PutUint32(data[12:], uint32(macho.TypeExec))
	default:
		machine := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
		if p.goarch() == "arm64" {
			machine = pe.IMAGE_FILE_MACHINE_ARM64
		}
		data = make([]byte, 128)
		copy(data, "MZ")
		binary.LittleEndian.PutUint32(data[0x3c:], 0x40)
		copy(data[0x40:], "PE\x00\x00")
		binary.LittleEndian.PutUint16(data[0x44:], machine)
	}
	return slices.Concat(data, []byte(strings.Repeat(p.key+" "+fill+"\n", 128)))
}

// writeStandIn makes this test binary a stand-in named name in dir, playing
// spec, and returns its path: name with .exe on Windows. The copy is written
// under executableWrites, as every executable these tests run is.
func writeStandIn(t *testing.T, dir, name string, spec standin.Spec) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self) //#nosec G304 -- the running test binary
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := standin.Path(dir, name)
	if err = writeExecutable(path, data); err != nil {
		t.Fatal(err)
	}
	if err = standin.WriteSpec(path, spec); err != nil {
		t.Fatal(err)
	}
	return path
}

// releaseHost is the release platform of the host the tests run on. It skips
// the test on a host the release builds nothing for, where an install tier
// has no package to install.
func releaseHost(t *testing.T) releasePlatform {
	t.Helper()
	host, ok := hostPlatform(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Skip("no release platform for this host")
	}
	return host
}

// standInServer is the Spec of a stand-in that runs as the stand-in MCP
// server answering ok.
func standInServer() standin.Spec {
	return standin.Spec{Env: map[string]string{fakeServerEnv: "ok"}}
}

// fakeProgramEnv makes this test binary answer as the program the runners
// are tested with: it prints "out", the base name of its working directory
// and the value of the variable fakeProgramEnv names on stdout, "err" on
// stderr, and exits with its first argument, or 3 without one.
const fakeProgramEnv = "RELEASE_PACKAGES_FAKE_PROGRAM"

// fakeProgram is the program fakeProgramEnv selects.
func fakeProgram(valueName string, args []string, stdout, stderr io.Writer) int {
	dir, _ := os.Getwd()
	fmt.Fprintf(stdout, "out %s %s\n", filepath.Base(dir), os.Getenv(valueName))
	fmt.Fprintln(stderr, "err")
	if len(args) == 0 {
		return 3
	}
	code, err := strconv.Atoi(args[0])
	if err != nil {
		return 125
	}
	return code
}

// testFloor is the size floor the validators are held to over stand-ins.
const testFloor = 1024

// releaseTree lays out a repository root with the repository files the
// builders read, frozen in testdata/build_packages.json, and a dist/ of
// stand-in binaries the binary checks can read, with the notices and a
// checksums.txt naming them all.
func releaseTree(t *testing.T) string {
	t.Helper()
	var record packagesRecord
	readRecord(t, "build_packages.json", &record)
	root := t.TempDir()
	for rel, text := range record.RepoFiles {
		writeFile(t, root, rel, []byte(text))
	}
	writeFile(t, root, iconPath, []byte("stand-in icon"))
	var sums strings.Builder
	write := func(name string, data []byte) {
		writeFile(t, root, "dist/"+name, data)
		fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(data), name)
	}
	for _, p := range releasePlatforms {
		write(p.asset, standInBinary(p, "release"))
	}
	write(noticesName, []byte(noticesHeader+"\n\nstand-in notices\n"))
	writeFile(t, root, "dist/checksums.txt", []byte(sums.String()))
	return root
}

// build runs one builder over a release tree and fails the test unless it
// succeeds.
func build(t *testing.T, root string, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := runIn(root, args, &stdout, &stderr, noEnv); code != 0 {
		t.Fatalf("%q exited %d: %s", args, code, stderr.String())
	}
}

// rewriteZip rewrites the archive at file through edit, which receives every
// entry in order with its bytes and mode and returns the entries to write.
// Each is written with its mode as given, so a test can drop the file type
// bits or the execute bit.
func rewriteZip(t *testing.T, file string, edit func([]zipFixtureEntry) []zipFixtureEntry) {
	t.Helper()
	archive, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var entries []zipFixtureEntry
	for _, f := range archive.File {
		entries = append(entries, zipFixtureEntry{name: f.Name, data: readEntry(t, f), mode: f.ExternalAttrs >> 16})
	}
	if stepErr := archive.Close(); stepErr != nil {
		t.Fatal(stepErr)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range edit(entries) {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate, CreatorVersion: 3<<8 | 20, ExternalAttrs: entry.mode << 16}
		var w io.Writer
		if entry.streamed {
			w, err = writer.CreateHeader(header)
		} else {
			header.CompressedSize64 = uint64(len(entry.data))
			header.UncompressedSize64 = uint64(len(entry.data))
			header.Method = zip.Store
			header.CRC32 = crc32Of(entry.data)
			header.Extra = entry.extra
			w, err = writer.CreateRaw(header)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, stepErr := w.Write(entry.data); stepErr != nil {
			t.Fatal(stepErr)
		}
	}
	if stepErr := writer.Close(); stepErr != nil {
		t.Fatal(stepErr)
	}
	if stepErr := os.WriteFile(file, out.Bytes(), 0o600); stepErr != nil {
		t.Fatal(stepErr)
	}
}

// zipFixtureEntry is one entry rewriteZip writes: streamed writes it with a
// data descriptor, and extra is its extra field.
type zipFixtureEntry struct {
	name     string
	data     []byte
	mode     uint32
	streamed bool
	extra    []byte
}

// crc32Of is the CRC a zip records for data.
func crc32Of(data []byte) uint32 { return crc32.ChecksumIEEE(data) }

// replaceEntry returns an edit that replaces one entry's bytes.
func replaceEntry(name string, data []byte) func([]zipFixtureEntry) []zipFixtureEntry {
	return func(entries []zipFixtureEntry) []zipFixtureEntry {
		for i := range entries {
			if entries[i].name == name {
				entries[i].data = data
			}
		}
		return entries
	}
}

// editEntry returns an edit that rewrites one entry's text, once.
func editEntry(name, old, replacement string) func([]zipFixtureEntry) []zipFixtureEntry {
	return func(entries []zipFixtureEntry) []zipFixtureEntry {
		for i := range entries {
			if entries[i].name == name {
				entries[i].data = []byte(strings.Replace(string(entries[i].data), old, replacement, 1))
			}
		}
		return entries
	}
}

// dropEntry returns an edit that leaves one entry out.
func dropEntry(name string) func([]zipFixtureEntry) []zipFixtureEntry {
	return func(entries []zipFixtureEntry) []zipFixtureEntry {
		return slices.DeleteFunc(entries, func(e zipFixtureEntry) bool { return e.name == name })
	}
}

// setMode returns an edit that records one entry under another mode.
func setMode(name string, mode uint32) func([]zipFixtureEntry) []zipFixtureEntry {
	return func(entries []zipFixtureEntry) []zipFixtureEntry {
		for i := range entries {
			if entries[i].name == name {
				entries[i].mode = mode
			}
		}
		return entries
	}
}

// wantProblem fails the test unless one problem names want.
func wantProblem(t *testing.T, problems []string, want string) {
	t.Helper()
	if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
		t.Errorf("problems %q, want one naming %q", problems, want)
	}
}

// TestReadVerified_RefusesARecordItCannotTrust covers the record a builder
// leaves: absent, unreadable, unverified, of another version, or without the
// notices' digest, each a problem, and removed once read when asked.
func TestReadVerified_RefusesARecordItCannotTrust(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, record, want string
	}{
		{name: "absent", want: "assembled without verified-binaries.json"},
		{name: "not JSON", record: "{", want: "is not the record a builder writes"},
		{name: "unverified", record: `{"version":"9.8.7","verified":false,"notices":"x"}`, want: "packaged with --allow-unverified"},
		{name: "another version", record: `{"version":"1.0.0","verified":true,"notices":"x"}`, want: "records version 1.0.0, but this is 9.8.7"},
		{name: "no notices", record: `{"version":"9.8.7","verified":true}`, want: "records no digest for THIRD_PARTY_NOTICES"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			if tc.record != "" {
				writeFile(t, dir, verifiedManifest, []byte(tc.record))
			}
			var stdout, stderr bytes.Buffer
			v := newValidation("validate-test", dir, "9.8.7", 1, &stdout, &stderr)
			v.readVerified(dir, true)
			wantProblem(t, v.problems, tc.want)
			// A record that does not decode stays, for the operator to read;
			// one that decodes is taken out of the publish directory.
			_, err := os.Stat(filepath.Join(dir, verifiedManifest))
			switch {
			case tc.name == "not JSON" && err != nil:
				t.Errorf("a record that does not decode was removed: %v", err)
			case tc.name != "not JSON" && err == nil:
				t.Error("the record is still beside the packages after it was read")
			}
		})
	}
}

// TestCheckBinary_HoldsABinaryToItsPlatform covers the binary checks: a
// stand-in of the right format and machine passes, and one below the floor,
// one that is no executable, one for another machine, a universal Mach-O and
// one whose digest is not the recorded one are each named.
func TestCheckBinary_HoldsABinaryToItsPlatform(t *testing.T) {
	t.Parallel()

	linux, darwin := releasePlatforms[0], releasePlatforms[3]
	good := standInBinary(linux, "x")
	record := &verified{Binaries: map[string]string{"k": sha256Hex(good)}}
	thin := standInBinary(darwin, "x")
	universal := make([]byte, 28, 28+len(thin))
	for i, word := range []uint32{macho.MagicFat, 1, uint32(macho.CpuArm64), 0, 28, uint32(len(thin))} { //#nosec G115 -- a fixture of a few KiB
		binary.BigEndian.PutUint32(universal[4*i:], word)
	}
	universal = append(universal, thin...)
	for _, tc := range []struct {
		name  string
		p     releasePlatform
		data  []byte
		floor int // testFloor when zero
		want  string
	}{
		{name: "the right one", p: linux, data: good},
		{name: "exactly at the floor", p: linux, data: good, floor: len(good)},
		{name: "one byte below the floor", p: linux, data: good, floor: len(good) + 1, want: fmt.Sprintf("below the %d floor", len(good)+1)},
		{name: "cut short", p: linux, data: good[:100], want: "below the 1024 floor"},
		{name: "not an executable", p: linux, data: bytes.Repeat([]byte("x"), 2048), want: "is not an ELF, 64-bit Mach-O or PE file"},
		{name: "another machine", p: releasePlatforms[1], data: good, want: "for linux/amd64, not for linux-arm64"},
		{name: "another system", p: darwin, data: good, want: "not for darwin-arm64"},
		{name: "a universal file of the right machine alone", p: darwin, data: universal, want: "the binary is a universal Mach-O file for darwin/arm64, not for darwin-arm64"},
		{name: "another digest", p: linux, data: standInBinary(linux, "swapped"), want: "but the release's signed checksums.txt named"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			v := newValidation("validate-test", t.TempDir(), "9.8.7", cmp.Or(tc.floor, testFloor), &stdout, &stderr)
			v.checkBinary("pkg", tc.p, tc.data, record, "k")
			if tc.want == "" {
				if len(v.problems) != 0 {
					t.Errorf("problems %q, want none", v.problems)
				}
				return
			}
			wantProblem(t, v.problems, tc.want)
		})
	}
}

// TestNewestGlibc_ReadsTheNewestVersionDemanded covers the glibc floor's
// reading of symbol versions.
func TestNewestGlibc_ReadsTheNewestVersionDemanded(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		data         string
		major, minor int
	}{
		{data: "no versions"},
		{data: "GLIBC_2.2.5 GLIBC_2.17 GLIBC_2.3", major: 2, minor: 17},
		{data: "GLIBC_2.34 GLIBC_2.17", major: 2, minor: 34},
		{data: "GLIBC_3.0 GLIBC_2.40", major: 3},
		{data: "GLIBC_2.99999999999999999999 GLIBC_2.5", major: 2, minor: 5},
	} {
		t.Run(tc.data, func(t *testing.T) {
			t.Parallel()

			if major, minor := newestGlibc([]byte(tc.data)); major != tc.major || minor != tc.minor {
				t.Errorf("newestGlibc(%q) = %d.%d, want %d.%d", tc.data, major, minor, tc.major, tc.minor)
			}
		})
	}
}

// TestValidators_WithTheInstallTierOnAndNoPackages_FailWithoutSkippingIt
// verifies that a run given no --no-install asks for the install tier, which
// it does not say it skipped, and that over a tree with no packages the run
// fails before that tier installs anything.
func TestValidators_WithTheInstallTierOnAndNoPackages_FailWithoutSkippingIt(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"validate-npm", "validate-pypi", "validate-nuget"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := runIn(t.TempDir(), []string{name, "--version", "9.8.7"}, &stdout, &stderr, noEnv)
			if code != 1 || !strings.Contains(stderr.String(), "failure(s)") {
				t.Errorf("exit %d, stderr %q; want 1 and the failure count", code, stderr.String())
			}
			for _, unwanted := range []string{"skipped", "runtime:", "handshake"} {
				if strings.Contains(stdout.String()+stderr.String(), unwanted) {
					t.Errorf("stdout %q, stderr %q; want nothing said of %q", stdout.String(), stderr.String(), unwanted)
				}
			}
		})
	}
}

// TestValidators_RefuseACommandLineTheyCannotUse covers the flags the three
// validators share: an argument beside the flags, a flag they do not know and
// a missing version are usage errors.
func TestValidators_RefuseACommandLineTheyCannotUse(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"validate-npm", "validate-pypi", "validate-nuget"} {
		for _, args := range [][]string{{"--version", "1.0.0", "extra"}, {"--nope"}, {}} {
			t.Run(name+" "+strings.Join(args, " "), func(t *testing.T) {
				t.Parallel()

				var stdout, stderr bytes.Buffer
				if code := runIn(t.TempDir(), append([]string{name}, args...), &stdout, &stderr, noEnv); code != 2 {
					t.Errorf("exit %d, want 2 (stderr %q)", code, stderr.String())
				}
			})
		}
	}
}
