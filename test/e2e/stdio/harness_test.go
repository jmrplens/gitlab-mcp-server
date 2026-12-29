// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// harness_test.go starts the real server binary over stdio and drives it the
// way a client does.
//
// stdio is this project's primary transport and, until this module existed,
// nothing anywhere started the binary and spoke it. The e2e suite drives an
// in-memory transport in the same process, which answers questions about tool
// behavior and none about the transport: no pipes, no process, no separation of
// stdout from stderr, and no environment-variable configuration, since HTTP mode
// takes flags instead.
//
// That gap is not theoretical. Two defects fixed in this batch were reachable
// on stdio and invisible to every gate: a nil dereference that killed the
// process on an ordinary tool call, and a keepalive ping that closed the
// session of any client speaking 2026-07-28 after 45 idle seconds — the latter
// held in place by a unit test asserting the ping should be there. Both were
// found by hand, against a binary, which is what this module automates.
//
// The binary is built once and started per test with its own environment,
// because stdio configuration is environment-driven and most of what is under
// test is configuration-dependent.
package stdioe2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// protocolVersion is the revision these tests speak unless a case says
// otherwise.
const protocolVersion = "2026-07-28"

// fakeGroupTotal is how many groups the fake instance holds. Deliberately more
// than one page: the number that made this worth testing was a real instance
// answering 20 of 137 under a description that said "List all".
const fakeGroupTotal = 137

// serverStopGrace is how long a session's cleanup lets the server leave on its
// own before it cancels the context, which kills it. Bounded rather than
// unbounded because a server that will not stop is a defect this module is
// meant to report, not one it should hang on.
const serverStopGrace = 10 * time.Second

var (
	buildOnce   sync.Once
	builtBinary string
	// builtDir is recorded separately from builtBinary because a failed build
	// leaves the directory created and the binary path empty — the one case
	// where cleanup matters most, since the run is about to end.
	builtDir string
	errBuild error
)

// binaryEnv names a server already built, to drive instead of building one.
//
// The Makefile's e2e targets build cmd/server once and hand it to every package
// that drives it, and until this was read here the three transport modules were
// the packages that ignored it: a run that had already staged a binary still
// paid for a compile per module. What the variable means is the same in all
// four places; how it is resolved is not. The harness reads it through the
// run's settings, which overlay .env and test/e2e/.env.docker on the process
// environment, so a value written in one of those files reaches it. Here it is
// the process environment and nothing else — a Makefile target's export, or a
// caller's own — and an entry in .env reaches this module through neither.
const binaryEnv = "E2E_SERVER_BINARY"

// serverBinary returns the path of the server these tests drive: the one
// E2E_SERVER_BINARY names, or one built once for the whole package, and ends
// the test when neither can be had.
//
// Building rather than importing is the point of the module: what is under test
// is the process — its pipes, its streams, its exit — and a test that imported
// package main would be testing its own assembly of it instead.
//
// A path that names nothing is refused rather than built around. Falling back
// to a compile would answer a typo by silently driving a different binary from
// the one the operator staged, and the run would no longer be testing what
// they meant to test.
func serverBinary(t *testing.T) string {
	t.Helper()
	if prebuilt := os.Getenv(binaryEnv); prebuilt != "" {
		if refusal := prebuiltBinaryRefusal(); refusal != "" {
			t.Fatalf("%s names %s, which cannot be used: %s", binaryEnv, prebuilt, refusal)
		}
		staged, err := stagedBinary(prebuilt)
		if err != nil {
			t.Fatalf("%s names %s, which cannot be used: %v", binaryEnv, prebuilt, err)
		}
		return staged
	}
	bin, err := buildServerBinary()
	if err != nil {
		t.Fatalf("building the server binary: %v", err)
	}
	return bin
}

// stagedBinary resolves what E2E_SERVER_BINARY names to an absolute path this
// harness can execute, or says why it cannot.
//
// Absolute, because the path is executed rather than only read, and a relative
// one names two different files here: os.Stat resolves it against the test
// binary's own directory, which is this package's, while exec resolves it
// against the Cmd.Dir startSessionIn sets — and choosing a working directory is
// not an edge case in this module, it is what the cases about an untrusted
// workspace are for. A relative path therefore used to pass the check and then
// fail to start in exactly those cases, with fork/exec naming the path and
// nothing naming the variable it came from.
//
// Regular and executable, because a stat alone accepts a directory and a file
// nothing can run. An operator who pointed the variable at the staging
// directory rather than at the binary inside it got "fork/exec …: permission
// denied" out of cmd.Start, which names neither the variable nor what is wrong
// with what it names, and saying both is the whole reason this check exists
// rather than being left to exec.
func stagedBinary(prebuilt string) (string, error) {
	abs, err := filepath.Abs(prebuilt)
	if err != nil {
		return "", err
	}
	//#nosec G703 -- the path is E2E_SERVER_BINARY, chosen by whoever runs the tests, and statting it is the smaller half of what this run does with it: the next thing is to execute it as the server under test.
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("it is not a regular file (mode %s)", info.Mode())
	}
	// Windows has no executable bit — os.Stat reports 0666 or 0444 there, from
	// the read-only attribute — so this half of the check would refuse every
	// staged binary on that platform rather than the ones that cannot run.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("it is not executable (mode %s)", info.Mode())
	}
	return abs, nil
}

// buildServerBinary builds cmd/server once for the whole package and returns
// its path.
//
// It takes no testing.T, and the build directory is not a t.TempDir, for one
// reason: the build is shared by every test in the package, so the first test
// to arrive would own a directory removed when that test ended, leaving every
// later test pointing at nothing. The package's TestMain removes it instead.
func buildServerBinary() (string, error) {
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gitlab-mcp-stdioe2e")
		if err != nil {
			errBuild = err
			return
		}
		builtDir = dir
		out := filepath.Join(dir, "gitlab-mcp-server")
		if runtime.GOOS == "windows" {
			// exec refuses a file with no executable extension there, and
			// go build -o writes exactly the name it is given.
			out += ".exe"
		}
		// The build arguments and the bound come from the race seam, so a
		// `go test -race` run builds an instrumented server rather than
		// driving an uninstrumented one (harness_race_test.go).
		ctx, cancel := context.WithTimeout(context.Background(), serverBuildTimeout)
		defer cancel()
		args := serverBuildArgs(out)
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = repoRoot()
		if output, runErr := cmd.CombinedOutput(); runErr != nil {
			errBuild = fmt.Errorf("building cmd/server: %w\n%s", runErr, output)
			return
		}
		builtBinary = out
	})
	return builtBinary, errBuild
}

// repoRoot walks up to the directory holding go.mod.
func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

// session is a running server process and the two pipes a client talks to it
// through.
type session struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser

	// stdoutLines carries what the server writes to stdout, a line at a time,
	// from the one goroutine that reads the pipe ([session.readStdout]), and
	// is closed when the pipe is. Every read of stdout receives from it and
	// none touches the pipe, so a read that gives up leaves nothing behind
	// that could take the next line (stdout_reader_test.go).
	stdoutLines chan string
	// stdoutErr is the error that ended the reader, written before
	// stdoutLines is closed and so read only by a receive that found it
	// closed.
	stdoutErr error
	// stopReading is closed by the session's cleanup, after which the reader
	// drops what it reads rather than waiting for a test to take it, so a
	// server writing to a pipe nobody reads any more is never held on the
	// write while it is asked to stop.
	stopReading chan struct{}

	// exited is closed by the one goroutine that reaps the process. Everything
	// asking whether the server is still there reads it rather than waiting
	// again: a second Wait on a reaped child answers ErrProcessDone, which
	// cannot be told from a real failure.
	exited chan struct{}
	// state is what the reaper found, for the callers that report an exit code.
	state atomic.Pointer[os.ProcessState]
	// expectedExit is set by [session.waitExit], which every helper that asks
	// the server to stop goes through. Without it the cleanup cannot tell an
	// exit a test was about from one the server took by itself.
	expectedExit atomic.Bool
	// readStderr reads back the file the server's stderr goes to.
	readStderr func() string

	mu sync.Mutex
	// notifications holds every notification call read past while waiting
	// for a response, in arrival order, for the tests that want them.
	notifications []map[string]any
}

// startSession launches the binary with the given environment and returns a
// live session.
//
// The environment is replaced rather than extended, apart from PATH: stdio
// configuration comes from the environment, so a developer's own GITLAB_URL or
// TOOL_SURFACE would otherwise decide what the test exercises. This is the same
// class of mistake as a generator reading TOOL_SURFACE at the call site, and it
// is worth being deliberate about here, where a leaked variable would silently
// change which tool surface is under test.
func startSession(t *testing.T, env map[string]string) *session {
	t.Helper()
	return startSessionIn(t, "", env)
}

// startSessionInDir is startSession with the process's working directory
// chosen by the caller.
//
// It exists because the working directory is untrusted input on stdio: an MCP
// client sets it to whatever workspace it has open, so its contents arrive
// with a cloned repository rather than from the person running the server.
// Whether the server reads anything out of it is a property of the process
// and can only be tested by choosing one.
func startSessionInDir(t *testing.T, dir string, env map[string]string) *session {
	t.Helper()
	return startSessionIn(t, dir, env)
}

// startSessionWithArgs is startSession for a case that needs the binary to be
// given flags.
//
// stdio configuration is environment-driven, so almost nothing here passes
// arguments; --transport is the exception, because what it reads is a property
// of the process that only exists once there is a process.
func startSessionWithArgs(t *testing.T, env map[string]string, args ...string) *session {
	t.Helper()
	return startSessionIn(t, "", env, args...)
}

// startSessionIn is what the three wrappers above share. An empty dir keeps the
// Go default, which is this package's own directory, so a caller that does not
// care about the working directory is unaffected by one that does.
func startSessionIn(t *testing.T, dir string, env map[string]string, args ...string) *session {
	t.Helper()

	bin := serverBinary(t)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, args...)
	prepareForTermination(cmd)
	cmd.Dir = dir

	environ := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	// Before the caller's own entries, so a test that needs to say something
	// else about GORACE still can.
	environ = append(environ, raceEnviron()...)
	// The environment is built from scratch here, so GOCOVERDIR reaches the
	// child only because this line puts it there: an instrumented binary that
	// inherited nothing would write its counters nowhere and announce that on
	// its stderr. A plain binary ignores the variable, so this costs an
	// ordinary run nothing (coverage_test.go).
	environ = append(environ, coverEnviron(t)...)
	for k, v := range env {
		environ = append(environ, k+"="+v)
	}
	// os.UserHomeDir reads HOME on Unix and USERPROFILE on Windows, and the
	// server resolves its home through it: the env file it loads and the home
	// directory it drops as an implicit allow-list root both hang off that
	// answer. Mirror the effective HOME into the platform's own variable, or a
	// test that sets HOME configures a home the server never looks at.
	environ = withPlatformHome(environ)
	cmd.Env = environ

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatalf("stdout pipe: %v", err)
	}
	readStderr := captureStderr(t, cmd)
	if startErr := cmd.Start(); startErr != nil {
		cancel()
		t.Fatalf("starting the server: %v", startErr)
	}

	s := &session{
		cmd:         cmd,
		stdin:       stdin,
		stdoutLines: make(chan string, stdoutLineBuffer),
		stopReading: make(chan struct{}),
		exited:      make(chan struct{}),
		readStderr:  readStderr,
	}
	go s.readStdout(stdout)

	// The one reaper. Started with the process rather than on demand, because
	// alive() has to answer before anybody has asked the process to stop, and
	// a check that has to wait first cannot answer that question.
	go func() {
		state, _ := cmd.Process.Wait()
		s.state.Store(state)
		close(s.exited)
	}()

	t.Cleanup(func() {
		// Asked before stdin is closed, because closing it is how this harness
		// asks the server to stop and an exit after that says nothing. A
		// process already gone at this point went on its own, which under
		// GORACE=halt_on_error=1 is what a race report looks like: the report
		// lands in the captured stderr of a test that made its last assertion
		// and passed, and nothing else would ever mention it.
		if !s.expectedExit.Load() {
			select {
			case <-s.exited:
				t.Errorf("the server exited on its own during the test (%s), which no test here asks it to do\nstderr: %s",
					s.exitStatus(), s.stderrText())
			default:
			}
		}
		// The reader stops handing lines on before stdin closes, so whatever
		// the server writes on its way out is read and dropped rather than
		// left to fill a pipe the server would then block on.
		close(s.stopReading)
		_ = stdin.Close()
		// Closing stdin is how a client asks this server to stop, and this
		// wait is what gives it time to go on its own. It used to cancel the
		// context on the next line, which is a kill, and a killed process runs
		// no exit hook: an instrumented binary writes its counter file when it
		// exits normally, so every child of this module was racing a SIGKILL
		// for the flush and the profile was short by whatever lost. The cancel
		// stays as the fallback for a server that does not go.
		select {
		case <-s.exited:
		case <-time.After(serverStopGrace):
		}
		cancel()
		// Not Cmd.Wait: the reaper above already collected the child, so this
		// would answer ErrProcessDone and could not be told from a real
		// failure. Waiting on the reaper is the same barrier without the
		// ambiguity.
		select {
		case <-s.exited:
		case <-time.After(10 * time.Second):
		}
	})
	return s
}

// send writes one JSON-RPC message.
func (s *session) send(t *testing.T, msg string) {
	t.Helper()
	if _, err := io.WriteString(s.stdin, msg+"\n"); err != nil {
		// A broken pipe here means the process is gone. Saying so is worth the
		// line: the raw error names the syscall and not the cause, and "the
		// server exited" is the finding in every case that produces it.
		t.Fatalf("the server is no longer running (%v)\nstderr: %s", err, s.stderrText())
	}
}

// readMessage returns the next line the server writes to stdout, decoded.
//
// It fails rather than blocking forever when the server says nothing, since a
// server that has died mid-handshake is the exact failure this module exists to
// catch and a hung test reports it as a timeout with no detail.
func (s *session) readMessage(t *testing.T, within time.Duration) map[string]any {
	t.Helper()
	_, decoded := s.readRawMessage(t, within)
	return decoded
}

// readRawMessage is readMessage returning the line as the server wrote it
// beside its decoding, for a case about the bytes on the pipe rather than the
// value they carry: a decoder reads 1 and 1.0 as the same number, and a client
// that refuses the second is the reason one case here exists.
func (s *session) readRawMessage(t *testing.T, within time.Duration) (string, map[string]any) {
	t.Helper()

	line, decoded, err := s.tryReadRawMessage(within)
	switch {
	case err == nil:
		return line, decoded
	case errors.Is(err, errStdoutClosed):
		t.Fatalf("the server closed stdout without answering: %v (stderr: %s)", err, s.stderrText())
	case errors.Is(err, errNotJSON):
		// The most useful failure this module can produce: something that is
		// not JSON-RPC on stdout breaks every client, whatever it is.
		t.Fatalf("stdout carried a line that is not JSON: %q\nstderr: %s", line, s.stderrText())
	default:
		t.Fatalf("the server did not answer within %s (stderr: %s)", within, s.stderrText())
	}
	return "", nil
}

// call sends a request and returns the response carrying its id.
//
// Matching on the id is what makes this a call rather than "the next line".
// The server speaks unprompted: after initialize it announces the catalog it
// registered once the transport was connected, as tools, prompts and resources
// list_changed notifications, and a reader that took the next line for the
// answer was one message behind from then on. Every later assertion then ran
// against a notification, which has no error and so never failed, and the real
// responses piled up unread in the pipe. On Windows, whose pipe is smaller than
// Linux's, four of those were enough to block the server's write and hold its
// shutdown forever, which is how this surfaced. Notifications read past are
// kept in notifications; a response to some other request is a failure, since
// nothing here sends two requests without reading the first one back.
func (s *session) call(t *testing.T, msg string) map[string]any {
	t.Helper()
	_, got := s.callRaw(t, msg)
	return got
}

// callRaw is call returning the response line as it crossed the pipe beside
// its decoding (see readRawMessage).
func (s *session) callRaw(t *testing.T, msg string) (string, map[string]any) {
	t.Helper()

	want := requestIDOf(t, msg)
	s.send(t, msg)
	for {
		line, got := s.readRawMessage(t, callTimeout)
		if _, isCall := got["method"]; isCall && got["id"] == nil {
			s.mu.Lock()
			s.notifications = append(s.notifications, got)
			s.mu.Unlock()
			continue
		}
		if !sameID(got["id"], want) {
			s.mu.Lock()
			passed := len(s.notifications)
			s.mu.Unlock()
			t.Fatalf("waiting for the response to id %v, read a message for id %v after passing %d notification(s): %v\nstderr: %s",
				want, got["id"], passed, got, s.stderrText())
		}
		return line, got
	}
}

// requestIDOf reads the id out of an outgoing request, failing on a message
// that has none: a notification is sent with send, not call.
func requestIDOf(t *testing.T, msg string) any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(msg), &decoded); err != nil {
		t.Fatalf("call was given a message that is not JSON: %q: %v", msg, err)
	}
	id, ok := decoded["id"]
	if !ok || id == nil {
		t.Fatalf("call was given a message without an id; use send for a notification: %q", msg)
	}
	return id
}

// sameID compares two JSON-RPC ids as the decoder produced them, a number or a
// string, without caring which of the two spellings each side used.
func sameID(a, b any) bool {
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// alive reports whether the server process is still running.
func (s *session) alive() bool {
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

// exitStatus describes how the process ended, in a form that makes sense
// whether or not the reaper had recorded it by the time it was asked.
func (s *session) exitStatus() string {
	if state := s.state.Load(); state != nil {
		return state.String()
	}
	return "exit status not recorded"
}

// captureStderr points the process's stderr at a file and returns what reads it
// back.
//
// A file, because a pipe needs a goroutine here to copy it, and nothing orders
// that copy with the reply on stdout. A line the server wrote before answering
// could still be in the pipe when the reply arrived, so a read right after it
// could miss the line it needed, and worse, a count or an assertion that a line
// is absent could pass with that line on its way. A write to a file is readable
// once it returns, so everything the server wrote before a reply is there when
// the reply arrives, and no wait has to stand in for that order. What can still
// need a wait is a line with no order to the reply ([session.waitForStderr]).
//
// A read that fails fails the test rather than reading as no output, which an
// assertion of absence would take for a pass.
func captureStderr(t *testing.T, cmd *exec.Cmd) func() string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "server-stderr.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("creating the file the server's stderr goes to: %v", err)
	}
	// Runs after the cleanup that stops the process, which is registered later,
	// and before the one that removes the directory, since Windows removes no
	// file somebody still holds open.
	t.Cleanup(func() { _ = file.Close() })
	cmd.Stderr = file

	return func() string {
		output, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Errorf("reading the server's stderr: %v", readErr)
		}
		return string(output)
	}
}

// stderrText returns everything the server has logged so far.
func (s *session) stderrText() string {
	return s.readStderr()
}

// waitForStderr returns the server's stderr once it contains needle, and fails
// the test if it does not within the window.
//
// A line the server writes before it answers is on stderr when the answer
// arrives ([captureStderr]), so this is what a test needs for a line with no
// such order: the startup goroutine opens the readiness gate before it logs that
// the catalog is ready, so a call can be answered first. An absence assertion
// that follows should anchor on a line the server always writes after the one
// it denies.
func (s *session) waitForStderr(t *testing.T, needle string, within time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		text := s.stderrText()
		if strings.Contains(text, needle) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("stderr did not carry %q within %s\nstderr: %s", needle, within, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// request builds a JSON-RPC request carrying the per-request _meta a
// 2026-07-28 client sends.
func request(id int, method, params string) string {
	return requestFrom(`{"name":"stdio-e2e","version":"1"}`, id, method, params)
}

// requestFrom is request sent by the client clientInfo names, a JSON object.
// At 2026-07-28 the _meta of a session's first request is where the server
// learns who the client says it is, since there is no initialize.
func requestFrom(clientInfo string, id int, method, params string) string {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"` + protocolVersion + `",` +
		`"io.modelcontextprotocol/clientCapabilities":{},` +
		`"io.modelcontextprotocol/clientInfo":` + clientInfo + `}`
	if params == "" {
		params = "{" + meta + "}"
	} else {
		params = params[:len(params)-1] + "," + meta + "}"
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
}

// currentUserArguments asks for the caller's own user, the cheapest tool call
// that reaches GitLab: the fake answers it from /api/v4/user, and it is what
// the tool-call rate limit is charged for.
const currentUserArguments = `{"name":"gitlab_execute_action","arguments":{"action":"user.current","params":{}}}`

// currentUserCall is that tool call as a 2026-07-28 request with the given id.
func currentUserCall(id int) string {
	return request(id, "tools/call", currentUserArguments)
}

// served reports whether a tools/call was answered with a result its handler
// produced without error. A refusal never is, and neither is an action the
// catalog does not know, which is answered as a result flagged isError and so
// passes every check that only asks whether the call came back.
func served(got map[string]any) bool {
	result, ok := got["result"].(map[string]any)
	return ok && got["error"] == nil && result["isError"] != true
}

// fakeGitLab is a running fake instance and what a test can observe about it.
type fakeGitLab struct {
	// URL is the base address to point the server at.
	URL string
	// entered is closed the first time a request reaches the blocking
	// endpoint, so a test can wait for a call to be genuinely in flight
	// instead of guessing at a duration.
	entered chan struct{}
	arrived sync.Once
	// scopes is what the personal-access-token endpoint reports for the token
	// in use; nil leaves the endpoint unanswered, which is the "detection
	// unavailable" case every other test relies on. Set it before the server
	// starts, since the server asks once at startup.
	scopes []string
	// issuesCreated counts the issue creations that reached the instance, so a
	// test can tell a write GitLab was asked to make from one the server
	// withheld before sending anything.
	issuesCreated atomic.Int32
	// branchesProtected counts the branch protections that reached the
	// instance, so a test can tell a call that was sent from one a schema
	// refused.
	branchesProtected atomic.Int32
	// issuesDeleted counts the deletions of issue 1 that reached the instance,
	// so a test can tell a destructive call the server dispatched from one it
	// refused, previewed or withheld before sending anything.
	issuesDeleted atomic.Int32
	// versionRefusal, when set, is the sentence GitLab refuses the version
	// endpoint with: a 403 carrying insufficient_granular_scope, what a
	// fine-grained token not granted Metadata: Read is answered. Empty
	// answers the version. Set it before the server starts.
	versionRefusal string
	// versionScopeRefused, when set, refuses the version endpoint with a 403
	// carrying insufficient_scope, what GitLab answers a classic token whose
	// scopes do not reach it (self_rotate or read_repository alone). Set it
	// before the server starts.
	versionScopeRefused bool
	// versionReads counts the requests that reached the version endpoint.
	versionReads atomic.Int32
	// versionHold, when set, holds every answer of the version endpoint until
	// it is closed, which is how a test keeps the server's startup, whose
	// first request that is, from finishing before it has sent what it means
	// to send while the catalog is still being prepared. Set it before the
	// server starts.
	versionHold chan struct{}
	// namespacePlan, when set, is the plan the namespace listing reports for
	// the one namespace the token administers, the way GitLab.com reports a
	// subscription; empty leaves the listing unanswered. Set it before the
	// server starts.
	namespacePlan string
	// licenseUnread, when set, answers GET /api/v4/license with 502, which the
	// tier probe reads as a step GitLab did not answer, so the detected tier is
	// provisional and the stdio process asks it again (issue 1822). Unset, the
	// endpoint answers 404 as a CE instance's does, which the probe reads as a
	// whole answer. Set it before the server starts.
	licenseUnread atomic.Bool
	// version is the version the version endpoint reports; empty reports
	// 17.0.0, a release no fine-grained table records. Set it before the
	// server starts.
	version string
	// build is the build the version endpoint says the instance runs: "ce"
	// answers `"enterprise":false`, "ee" answers `"enterprise":true` and the
	// license read with none installed, and empty says neither, which is a
	// release or a proxy that leaves the key out. Set it before the server
	// starts.
	build string
	// licenseReads counts the requests that reached the license endpoint.
	licenseReads atomic.Int32
	// mergeRequestQueries holds the query of every listing of project 42's
	// merge requests that reached the instance, so a test can tell a filter
	// GitLab was sent from one the server refused.
	mergeRequestQueries chan string
	// grantScopes, when set, is the granular_scopes array GET
	// /personal_access_tokens/1 answers with, the grant of the token the self
	// endpoint describes with id 1; empty leaves the read unanswered. Set it
	// before the server starts.
	grantScopes string
	// grantHold, when set, holds every answer of the grant read until it is
	// closed, as versionHold does for the version. Set it before the server
	// starts.
	grantHold chan struct{}
	// grantReads counts the requests that reached the grant read.
	grantReads atomic.Int32
	// down, while set, answers every request 503, as an instance that is not
	// up yet does, so a test can start the server against it and bring it up
	// afterwards.
	down atomic.Bool
}

// awaitInFlightCall blocks until a call has reached the blocking endpoint.
func (f *fakeGitLab) awaitInFlightCall(t *testing.T, within time.Duration) {
	t.Helper()

	select {
	case <-f.entered:
	case <-time.After(within):
		t.Fatalf("no call reached the blocking endpoint within %s, so nothing was in flight to test", within)
	}
}

// startFakeGitLab serves the handful of endpoints the server probes at startup
// plus one project, so a tool call has something to answer with.
func startFakeGitLab(t *testing.T) *fakeGitLab {
	t.Helper()

	fake := &fakeGitLab{entered: make(chan struct{}), mergeRequestQueries: make(chan string, 16)}
	blocked := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", fake.serveVersion)
	mux.HandleFunc("/api/v4/personal_access_tokens/1", fake.serveGrant)
	mux.HandleFunc("/api/v4/namespaces", func(w http.ResponseWriter, _ *http.Request) {
		if fake.namespacePlan == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, `[{"id":1,"full_path":"paid-group","plan":"`+fake.namespacePlan+`"}]`)
	})
	mux.HandleFunc("/api/v4/license", func(w http.ResponseWriter, _ *http.Request) {
		fake.licenseReads.Add(1)
		// A 502 is a step GitLab did not answer, which leaves the tier
		// provisional; a 404 is a CE instance's whole answer. The default is
		// the 404 the catch-all handler gave before this route existed.
		if fake.licenseUnread.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if fake.build == "ee" {
			writeJSON(w, "null")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /api/v4/projects/42/merge_requests", func(w http.ResponseWriter, r *http.Request) {
		fake.mergeRequestQueries <- r.URL.RawQuery
		writeJSON(w, "[]")
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, `{"id":7,"username":"someone","name":"Some One"}`)
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		if fake.scopes == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		scopes, err := json.Marshal(fake.scopes)
		if err != nil {
			t.Errorf("encoding the fake token's scopes: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, `{"id":1,"name":"stdio-e2e","active":true,"scopes":`+string(scopes)+`}`)
	})
	mux.HandleFunc("/api/v4/projects/42", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, `{"id":42,"name":"proj","path_with_namespace":"g/proj","web_url":"http://example.invalid/g/proj"}`)
	})
	mux.HandleFunc("POST /api/v4/projects/42/issues", func(w http.ResponseWriter, _ *http.Request) {
		fake.issuesCreated.Add(1)
		writeJSON(w, `{"id":1,"iid":1,"project_id":42,"title":"sent to GitLab","state":"opened","web_url":"http://example.invalid/g/proj/-/issues/1"}`)
	})
	mux.HandleFunc("POST /api/v4/projects/42/protected_branches", func(w http.ResponseWriter, _ *http.Request) {
		fake.branchesProtected.Add(1)
		writeJSON(w, `{"id":1,"name":"main","push_access_levels":[{"id":1,"access_level":40,"access_level_description":"Maintainers"}]}`)
	})
	mux.HandleFunc("DELETE /api/v4/projects/42/issues/1", func(w http.ResponseWriter, _ *http.Request) {
		fake.issuesDeleted.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	// A collection larger than one page, answering exactly what was asked for
	// and reporting the rest through the pagination headers GitLab sends. It
	// honors per_page rather than ignoring it, so the number of items that
	// come back is itself the assertion about what the server requested.
	mux.HandleFunc("/api/v4/groups", func(w http.ResponseWriter, r *http.Request) {
		perPage := 20 // GitLab's own default, which is what an unset per_page gets
		if requested, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil && requested > 0 {
			perPage = min(requested, fakeGroupTotal)
		}
		w.Header().Set("X-Total", strconv.Itoa(fakeGroupTotal))
		w.Header().Set("X-Total-Pages", strconv.Itoa((fakeGroupTotal+perPage-1)/perPage))
		w.Header().Set("X-Page", "1")
		w.Header().Set("X-Per-Page", strconv.Itoa(perPage))
		if perPage < fakeGroupTotal {
			w.Header().Set("X-Next-Page", "2")
		}

		groups := make([]string, 0, perPage)
		for id := 1; id <= perPage; id++ {
			groups = append(groups, fmt.Sprintf(`{"id":%d,"name":"g%d","path":"g%d","full_path":"g%d","visibility":"private"}`, id, id, id, id))
		}
		writeJSON(w, "["+strings.Join(groups, ",")+"]")
	})
	// Project 99 never answers until the test is over, so a case can hold a
	// tool call in flight while it shuts the server down. It returns as soon as
	// the caller goes away, so a dead server does not leave it parked.
	mux.HandleFunc("/api/v4/projects/99", func(w http.ResponseWriter, r *http.Request) {
		// Announcing arrival is what lets a caller know the call is genuinely
		// in flight. A test that slept instead was asserting on the scheduler:
		// if the request had not started yet, closing stdin exercised the idle
		// path and the case passed without testing anything it claimed to.
		fake.arrived.Do(func() { close(fake.entered) })
		select {
		case <-blocked:
		case <-r.Context().Done():
		}
		writeJSON(w, `{"id":99,"name":"slow","path_with_namespace":"g/slow"}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fake.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	fake.URL = srv.URL
	t.Cleanup(srv.Close)
	// Registered after srv.Close so it runs before it: Close waits for
	// outstanding requests, and one parked on this channel would hold it.
	t.Cleanup(func() { close(blocked) })
	return fake
}

// serveVersion answers the version endpoint: held while versionHold is open,
// refused as GitLab refuses a classic token whose scopes do not reach it when
// versionScopeRefused is set, refused as it refuses a fine-grained token
// without Metadata: Read when versionRefusal is set, and otherwise the version
// the fake reports.
func (f *fakeGitLab) serveVersion(w http.ResponseWriter, r *http.Request) {
	f.versionReads.Add(1)
	if !released(f.versionHold, r) {
		return
	}
	if f.versionScopeRefused {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"insufficient_scope","error_description":"The request requires higher privileges than provided by the access token.","scope":"read_user ai_features ai_workflows api read_api"}`))
		return
	}
	if f.versionRefusal != "" {
		refusal, err := json.Marshal(map[string]string{"error": "insufficient_granular_scope", "error_description": f.versionRefusal})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(refusal)
		return
	}
	version := f.version
	if version == "" {
		version = "17.0.0"
	}
	enterprise := ""
	if f.build != "" {
		enterprise = `,"enterprise":` + strconv.FormatBool(f.build == "ee")
	}
	writeJSON(w, `{"version":"`+version+`","revision":"abcdef"`+enterprise+`}`)
}

// serveGrant answers the grant read of the token the self endpoint describes
// with id 1: held while grantHold is open, and unanswered while grantScopes is
// empty.
func (f *fakeGitLab) serveGrant(w http.ResponseWriter, r *http.Request) {
	f.grantReads.Add(1)
	if !released(f.grantHold, r) {
		return
	}
	if f.grantScopes == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, `{"id":1,"granular":true,"granular_scopes":`+f.grantScopes+`}`)
}

// released waits on hold, when there is one, and reports whether the request
// may be answered: false when its caller went away first.
func released(hold chan struct{}, r *http.Request) bool {
	if hold == nil {
		return true
	}
	select {
	case <-hold:
		return true
	case <-r.Context().Done():
		return false
	}
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

// baseEnv is the environment every case starts from: a fake GitLab, a token
// that looks real.
func baseEnv(gitlabURL string) map[string]string {
	return map[string]string{
		"GITLAB_URL":           gitlabURL,
		"GITLAB_TOKEN":         "glpat-stdio-e2e-token",
		"GITLAB_MCP_LOG_LEVEL": "info",
	}
}

// terminate sends SIGTERM and reports whether the process exited within the
// given window.
//
// Shutdown is a contract too: a client that stops its server expects the
// process to go away, and a supervisor that waits on it expects the same. A
// server that has to be killed is a server that may not have finished what it
// was doing.
func (s *session) terminate(t *testing.T, within time.Duration) bool {
	t.Helper()
	_, exited := s.terminateAndWait(t, within)
	return exited
}

// terminateAndWait sends SIGTERM and returns the exit status.
func (s *session) terminateAndWait(t *testing.T, within time.Duration) (code int, exited bool) {
	t.Helper()

	if err := signalTermination(s.cmd.Process); err != nil {
		t.Fatalf("sending %s: %v", terminationSignalName, err)
	}
	return s.waitExit(t, within)
}

// closeStdinAndWait closes the client's end of stdin and returns the exit
// status.
//
// This is the shutdown signal the stdio binding calls primary and portable, and
// the one a client that simply goes away produces.
func (s *session) closeStdinAndWait(t *testing.T, within time.Duration) (code int, exited bool) {
	t.Helper()

	if err := s.stdin.Close(); err != nil {
		t.Fatalf("closing stdin: %v", err)
	}
	return s.waitExit(t, within)
}

// waitExit reaps the process and returns its exit code.
//
// It reaps through Process.Wait rather than Cmd.Wait deliberately: Cmd.Wait
// closes the stdout pipe once it sees the process exit, and a read still in
// flight on it would fail rather than return what it had. Reading the status
// directly leaves the pipe alone.
func (s *session) waitExit(t *testing.T, within time.Duration) (code int, exited bool) {
	t.Helper()

	// Every helper that asks the server to stop arrives here, so this is the
	// one place that has to record that the exit about to happen is the test's
	// own doing and not a finding.
	s.expectedExit.Store(true)

	done := make(chan *os.ProcessState, 1)
	go func() {
		<-s.exited
		done <- s.state.Load()
	}()

	select {
	case state := <-done:
		if state == nil {
			t.Fatalf("the process could not be reaped\nstderr: %s", s.stderrText())
		}
		return state.ExitCode(), true
	case <-time.After(within):
		return 0, false
	}
}

// TestMain removes the binary this package builds once its tests are done.
//
// serverBinary deliberately cannot use t.TempDir: the binary is built under
// sync.Once for the whole package, and the first test to arrive would own a
// directory removed when that test ends, leaving every later test pointing at a
// path that no longer exists. TestMain is the scope that actually matches — it
// outlives every test and runs after all of them — so the reason for opting out
// of t.TempDir is not a reason to leak.
//
// It is worth doing rather than leaving to the operating system. Each build is
// around 68 MB, /tmp is not always cleared between runs, and a machine that
// runs this suite through a working day accumulates a copy per run. Enough of
// them had piled up here to be worth several gigabytes.
//
// The exit code is preserved, so a failing suite still fails.
func TestMain(m *testing.M) {
	code := m.Run()
	removeBuiltBinary()
	os.Exit(code)
}

// removeBuiltBinary deletes the temporary directory serverBinary created, if it
// created one.
//
// Keyed on the directory rather than the binary so a build that failed is
// cleaned up too: MkdirTemp succeeds before the compile does, so the failing
// case leaves a directory and no binary.
//
// Failure is ignored: this runs after the tests have reported, so there is
// nobody left to tell, and a leaked temporary file is not worth turning a
// passing suite red.
func removeBuiltBinary() {
	if builtDir == "" {
		return
	}
	_ = os.RemoveAll(builtDir)
}
