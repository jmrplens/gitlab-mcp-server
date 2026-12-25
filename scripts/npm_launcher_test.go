// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// npm_launcher_test.go tests npm/gitlab-mcp-server/cli.js, the launcher the
// npm package runs, on Linux, macOS and Windows, which are the systems its
// platform packages ship for. It is not named after cli.js as the other
// suites are named after their script: Go would read the js of
// npm_cli_js_test.go as GOOS=js and build the file on no platform this
// package is built for.
//
// The launcher resolves the platform package's binary and runs it with stdio
// inherited, so a client talking MCP to the launcher is talking to the
// server. What it owes the client beyond that is narrow and exact: argv
// reaches the server unchanged, the binary it runs is the one named for the
// system, the server's exit code or terminating signal comes back as the
// launcher's own, a signal sent to the launcher reaches the server, and under
// npm, whose shell swallows the signal a supervisor sends npx, the launcher
// notices its parent going and stops the server itself. Up to 3.1.0 it did
// none of the signal half: it waited in spawnSync, where no handler can run,
// so a SIGTERM ended the launcher and left the server running.
//
// Each case lays out the launcher in a node_modules tree beside a platform
// package whose binary is a stand-in. The stand-in records its own PID and
// its parent's, the arguments it was given and every signal it traps, so the
// cases read what the server saw rather than what the launcher printed. On a
// POSIX system it is a shell script; on Windows, where nothing runs one, it
// is this package's test binary copied in under the binary's name.
//
// The signal half is POSIX behavior and runs on Linux and macOS. On Windows
// the launcher forwards nothing and watches nothing, since Ctrl+C reaches
// every process of the console and a process keeps its parent's id after the
// parent exits: the cases that send a signal skip there, saying so, and one
// case holds that a parent gone under npm leaves the server to the console.

package scripts

import (
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// npmStub stands in for the server binary on a POSIX system. It writes its
// PID and its parent's, then one line per argument and one per signal it
// traps, to the files the case names, and behaves as STUB_MODE says: exit
// with a code, die by a signal, or wait until a signal arrives. The traps
// and the arguments come before the PIDs, which are what a case waits for
// before it sends a signal: written first, they let a signal that a loaded
// machine delivered before the trap end the stand-in by its default action,
// and the case read that as a launcher that forwarded nothing. A stand-in
// that cannot publish its PIDs exits 2, since a case kills the stand-in by
// them and would leave one that waited running.
const npmStub = `#!/bin/sh
trap 'echo TERM >> "$STUB_LOG"; exit 0' TERM
trap 'echo INT >> "$STUB_LOG"; exit 0' INT
trap 'echo HUP >> "$STUB_LOG"; exit 0' HUP
for a in "$@"; do
  printf 'arg=[%s]\n' "$a" >> "$STUB_LOG"
done
printf '%s %s\n' "$$" "$PPID" > "$STUB_PIDS.tmp" && mv "$STUB_PIDS.tmp" "$STUB_PIDS" || {
  printf 'stand-in: publishing the PIDs failed\n' >&2
  exit 2
}
case "$STUB_MODE" in
  exit)
    printf 'out from the server\n'
    exit "$STUB_CODE"
    ;;
  signal)
    trap - "$STUB_SIGNAL"
    kill -s "$STUB_SIGNAL" $$
    ;;
  wait)
    while :; do sleep 0.05; done
    ;;
esac
`

// npmNoSignals is why a case that sends a signal skips on Windows.
const npmNoSignals = "the launcher forwards no signal and watches no parent on win32, where there are no POSIX signals; TestNpmCLI_ParentGoneOnWindows_LeavesTheServerToTheConsole holds that"

// How long a case waits for something the launcher should do at once, and
// for the parent watch, which checks once a second.
const (
	npmSoon        = 5 * time.Second
	npmWatchPeriod = time.Second
)

func init() {
	standins["npm-server"] = npmServer
	standins["npm-parent"] = npmParent
}

// npmServer is npmStub for Windows, where no shell runs it: it records what
// npmStub records, its PIDs or exit status 2 included, and exits or waits as
// STUB_MODE says. A signal is not one of the modes, since Windows delivers
// none.
func npmServer(_ string, args []string) int {
	log, err := os.OpenFile(os.Getenv("STUB_LOG"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec // G703: STUB_LOG is a file in the scratch directory the test that started this stand-in created
	if err != nil {
		fmt.Fprintf(os.Stderr, "stand-in: opening the log: %v\n", err)
		return 2
	}
	for _, arg := range args {
		fmt.Fprintf(log, "arg=[%s]\n", arg)
	}
	_ = log.Close()
	pids := os.Getenv("STUB_PIDS")
	if err = os.WriteFile(pids+".tmp", fmt.Appendf(nil, "%d %d\n", os.Getpid(), os.Getppid()), 0o600); err == nil { //nolint:gosec // G703: STUB_PIDS is a file in the scratch directory the test that started this stand-in created
		err = os.Rename(pids+".tmp", pids) //nolint:gosec // G703: the same scratch file, renamed into place
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "stand-in: publishing the PIDs failed: %v\n", err)
		return 2
	}
	switch os.Getenv("STUB_MODE") {
	case "exit":
		fmt.Print("out from the server\n")
		code, convErr := strconv.Atoi(os.Getenv("STUB_CODE"))
		if convErr != nil {
			return 2
		}
		return code
	case "wait":
		time.Sleep(time.Duration(math.MaxInt64))
	}
	fmt.Fprintf(os.Stderr, "stand-in: unexpected STUB_MODE %q\n", os.Getenv("STUB_MODE"))
	return 2
}

// npmParent runs the command it is given and waits for it, which is all a
// parent does that npm starts the launcher under on Windows.
func npmParent(_ string, args []string) int {
	cmd := exec.Command(args[0], args[1:]...) //nolint:gosec,noctx // G204: the launcher the case asked its parent to run; the case kills the parent while it waits
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}

// npmTree is one node_modules tree with the launcher and a platform package.
type npmTree struct {
	work, cli, platformDir, binary, log, pids string
}

// npmBinaryName is the name the launcher runs the binary by on goos.
func npmBinaryName(goos string) string {
	if goos == "windows" {
		return "gitlab-mcp-server.exe"
	}
	return "gitlab-mcp-server"
}

// newNpmTree lays out the tree.
func newNpmTree(t *testing.T) *npmTree {
	t.Helper()
	node := requireTool(t, "node")
	out, err := exec.CommandContext(t.Context(), node, "-p", "process.platform + '-' + process.arch").Output()
	if err != nil {
		t.Fatalf("asking node for its platform key: %v", err)
	}
	work := t.TempDir()
	modules := filepath.Join(work, "node_modules", "@jmrp.io")
	tree := &npmTree{
		work:        work,
		cli:         filepath.Join(modules, "gitlab-mcp-server", "cli.js"),
		platformDir: filepath.Join(modules, "gitlab-mcp-server-"+strings.TrimSpace(string(out))),
		log:         filepath.Join(work, "log"),
		pids:        filepath.Join(work, "pids"),
	}
	tree.binary = filepath.Join(tree.platformDir, npmBinaryName(runtime.GOOS))
	copyFile(t, rootPath(t, "npm", "gitlab-mcp-server", "cli.js"), tree.cli, 0o644)
	if runtime.GOOS == "windows" {
		copyStandin(t, tree.binary, "npm-server", "")
	} else {
		writeFile(t, tree.binary, npmStub, 0o755)
	}
	writeFile(t, tree.log, "", 0o644)
	return tree
}

// env is a clean environment: no npm variables unless the case asks for
// them.
func (n *npmTree) env(mode string, npm bool, extra map[string]string) []string {
	set := map[string]string{"STUB_MODE": mode, "STUB_LOG": n.log, "STUB_PIDS": n.pids}
	if npm {
		set["npm_lifecycle_event"] = "npx"
	}
	maps.Copy(set, extra)
	return environ(set, func(name string) bool { return strings.HasPrefix(strings.ToLower(name), "npm_") })
}

// logged returns the lines the stand-in logged.
func (n *npmTree) logged(t *testing.T) []string {
	t.Helper()
	return strings.Fields(readFile(t, n.log))
}

// stubPIDs returns the stand-in's PID and its parent's, once it has written
// them, and kills both when the test ends.
func (n *npmTree) stubPIDs(t *testing.T) (server, parent int) {
	t.Helper()
	if !waitFor(npmSoon, func() bool { return readFile(t, n.pids) != "" }) {
		t.Fatal("the stand-in server never started")
	}
	fields := strings.Fields(readFile(t, n.pids))
	if len(fields) != 2 {
		t.Fatalf("the stand-in wrote %q", fields)
	}
	server, errServer := strconv.Atoi(fields[0])
	parent, errParent := strconv.Atoi(fields[1])
	if errServer != nil || errParent != nil {
		t.Fatalf("the stand-in wrote %q", fields)
	}
	t.Cleanup(func() {
		killPID(server)
		killPID(parent)
	})
	return server, parent
}

// background is a process a case started and waits for.
type background struct {
	cmd  *exec.Cmd
	done chan error
}

// startBackground starts argv out of the test's process group, so a signal
// sent to that group does not reach it, and kills it when the test ends if
// it is still running.
func startBackground(t *testing.T, argv, env []string) *background {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec,noctx // G204: running the program under test is what the test is for; the cleanup below kills it, and a context would kill it before the case had read how it ended
	cmd.Env = env
	detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting %s: %v", argv[0], err)
	}
	proc := &background{cmd: cmd, done: make(chan error, 1)}
	go func() { proc.done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-proc.done
	})
	return proc
}

// wait waits up to timeout for the process to end and returns its exit code.
func (b *background) wait(t *testing.T, timeout time.Duration) int {
	t.Helper()
	select {
	case err := <-b.done:
		b.done <- err
		code, _ := ending(t, b.cmd.ProcessState, err)
		return code
	case <-time.After(timeout):
		t.Fatalf("%s did not end within %s", b.cmd.Path, timeout)
	}
	return 0
}

// TestNpmServer_PIDFileItCannotPublish_ExitsInsteadOfWaiting verifies that a
// stand-in server whose PIDs never reach the file a case reads them from ends
// with a failure. The case learns the PIDs it has to kill from that file, so
// a stand-in that went on to wait would outlive the case with nobody left to
// end it. Windows plays the Go stand-in and the POSIX systems the shell one;
// the Go one is held here on every system.
func TestNpmServer_PIDFileItCannotPublish_ExitsInsteadOfWaiting(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("finding the test binary: %v", err)
	}
	for _, tc := range []struct {
		name string
		// shell runs npmStub instead of npmServer.
		shell bool
		// taken leaves a directory under the PID file's name, so the file is
		// written beside it and the rename is what fails. mv would move the
		// file into that directory, so the shell stand-in has no such case.
		taken bool
	}{
		{name: "the Go stand-in cannot write the file"},
		{name: "the Go stand-in cannot rename the file", taken: true},
		{name: "the shell stand-in cannot write the file", shell: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			pids := filepath.Join(work, "absent", "pids")
			if tc.taken {
				pids = filepath.Join(work, "pids")
				writeFile(t, filepath.Join(pids, "occupied"), "", 0o644)
			}
			argv := []string{self, standinArg, "npm-server", ""}
			if tc.shell {
				if runtime.GOOS == "windows" {
					t.Skip("no shell runs the stand-in on Windows, which plays the Go one")
				}
				stub := filepath.Join(work, "server")
				writeFile(t, stub, npmStub, 0o755)
				argv = []string{"/bin/sh", stub}
			}
			res := run(t, invocation{
				argv:    argv,
				env:     environ(map[string]string{"STUB_MODE": "wait", "STUB_LOG": filepath.Join(work, "log"), "STUB_PIDS": pids}, nil),
				timeout: npmSoon,
			})
			if res.code != 2 || !strings.Contains(res.stderr, "stand-in: publishing the PIDs failed") {
				t.Errorf("exit %d, want 2 and the failure named: %s", res.code, res.output())
			}
		})
	}
}

// runCLI runs the launcher to its end.
func (n *npmTree) runCLI(t *testing.T, env []string, args ...string) result {
	t.Helper()
	node := requireTool(t, "node")
	return run(t, invocation{argv: append([]string{node, n.cli}, args...), env: env, timeout: 2 * npmSoon})
}

// requirePOSIXSignals skips a case that sends a signal where none is
// delivered.
func requirePOSIXSignals(t *testing.T) {
	t.Helper()
	if !posixSignals {
		t.Skip(npmNoSignals)
	}
}

// TestNpmCLI_ArgumentsAndStdout_PassThroughAndTheExitCodeIsMirrored verifies
// the plain run of a server that exits.
func TestNpmCLI_ArgumentsAndStdout_PassThroughAndTheExitCodeIsMirrored(t *testing.T) {
	tree := newNpmTree(t)
	res := tree.runCLI(t, tree.env("exit", false, map[string]string{"STUB_CODE": "7"}), "--http", "a b", "")
	if res.code != 7 {
		t.Errorf("exit %d, want 7: %s", res.code, res.stderr)
	}
	if res.stdout != "out from the server\n" || res.stderr != "" {
		t.Errorf("stdout %q, stderr %q", res.stdout, res.stderr)
	}
	if got := readFile(t, tree.log); got != "arg=[--http]\narg=[a b]\narg=[]\n" {
		t.Errorf("the server was given %q", got)
	}
}

// TestNpmCLI_Binary_IsTheOneNamedForTheSystem verifies the name the launcher
// runs the binary by: gitlab-mcp-server.exe on Windows and
// gitlab-mcp-server everywhere else. The platform package here holds a
// binary under the other name too, one that exits 99, so a launcher that
// picked the wrong name runs it, or fails to start it, instead of the
// server.
func TestNpmCLI_Binary_IsTheOneNamedForTheSystem(t *testing.T) {
	tree := newNpmTree(t)
	other := "windows"
	if runtime.GOOS == "windows" {
		other = "linux"
	}
	writeFile(t, filepath.Join(tree.platformDir, npmBinaryName(other)), "#!/bin/sh\nexit 99\n", 0o755)
	res := tree.runCLI(t, tree.env("exit", false, map[string]string{"STUB_CODE": "0"}))
	if res.code != 0 {
		t.Errorf("exit %d, want the server's 0, so the launcher ran something other than %s: %s", res.code, filepath.Base(tree.binary), res.output())
	}
	if res.stdout != "out from the server\n" {
		t.Errorf("stdout %q", res.stdout)
	}
}

// TestNpmCLI_ServerKilledBySignal_KillsTheLauncherWithIt verifies that the
// launcher dies by the signal that ended the server. SIGTERM is one the
// launcher listens for, so the case fails if the launcher re-raises it
// without first removing its own handler: it would catch the signal and exit
// 143 instead of dying by it.
func TestNpmCLI_ServerKilledBySignal_KillsTheLauncherWithIt(t *testing.T) {
	requirePOSIXSignals(t)
	for _, tc := range []struct {
		name   string
		signal syscall.Signal
	}{
		{name: "TERM", signal: syscall.SIGTERM},
		{name: "KILL", signal: syscall.SIGKILL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newNpmTree(t)
			res := tree.runCLI(t, tree.env("signal", false, map[string]string{"STUB_SIGNAL": tc.name}))
			if res.signal != tc.signal {
				t.Errorf("the launcher ended with exit %d, signal %v; want death by %v: %s", res.code, res.signal, tc.signal, res.stderr)
			}
		})
	}
}

// TestNpmCLI_SignalToTheLauncher_ReachesTheServer verifies that each signal
// the launcher is sent reaches the server and ends it.
func TestNpmCLI_SignalToTheLauncher_ReachesTheServer(t *testing.T) {
	requirePOSIXSignals(t)
	node := requireTool(t, "node")
	for _, tc := range []struct {
		name   string
		signal syscall.Signal
	}{
		{name: "TERM", signal: syscall.SIGTERM},
		{name: "INT", signal: syscall.SIGINT},
		{name: "HUP", signal: syscall.SIGHUP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newNpmTree(t)
			proc := startBackground(t, []string{node, tree.cli, "--http", "a b", ""}, tree.env("wait", false, nil))
			server, launcher := tree.stubPIDs(t)
			if launcher != proc.cmd.Process.Pid {
				t.Fatalf("the server's parent is %d, the launcher is %d", launcher, proc.cmd.Process.Pid)
			}
			if err := proc.cmd.Process.Signal(tc.signal); err != nil {
				t.Fatalf("signaling the launcher: %v", err)
			}
			if code := proc.wait(t, npmSoon); code != 0 {
				t.Errorf("the launcher exited %d, want the server's 0", code)
			}
			if logged := tree.logged(t); !slices.Contains(logged, tc.name) {
				t.Errorf("the server logged %q, not the %s it was sent", logged, tc.name)
			}
			if alive(server) {
				t.Error("the server outlived the launcher")
			}
		})
	}
}

// shellAroundTheLauncher runs the launcher under a shell that does not exec
// it, as npm does, with extra in its environment, and returns the shell, the
// server's PID and the launcher's.
func (n *npmTree) shellAroundTheLauncher(t *testing.T, npm bool, extra map[string]string) (shell *background, server, launcher int) {
	t.Helper()
	node := requireTool(t, "node")
	shell = startBackground(t, []string{"/bin/sh", "-c", shellQuote(node) + ` "$0"; :`, n.cli}, n.env("wait", npm, extra))
	server, launcher = n.stubPIDs(t)
	return shell, server, launcher
}

// TestNpmCLI_ShellNpmRunsItThroughDies_StopsTheServer verifies the parent
// watch under npm.
func TestNpmCLI_ShellNpmRunsItThroughDies_StopsTheServer(t *testing.T) {
	requirePOSIXSignals(t)
	tree := newNpmTree(t)
	shell, server, launcher := tree.shellAroundTheLauncher(t, true, nil)
	tree.wantStoppedWithTheShell(t, shell, server, launcher)
}

// wantStoppedWithTheShell ends the shell npm would run the launcher through
// and fails the test unless the launcher then stops the server and ends.
func (n *npmTree) wantStoppedWithTheShell(t *testing.T, shell *background, server, launcher int) {
	t.Helper()
	if err := shell.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signaling the shell: %v", err)
	}
	shell.wait(t, npmSoon)
	if !waitFor(npmWatchPeriod+npmSoon, func() bool { return !alive(server) }) {
		t.Fatal("the server outlived the shell it was started under")
	}
	if logged := n.logged(t); !slices.Contains(logged, "TERM") {
		t.Errorf("the server logged %q, not the TERM the launcher should send", logged)
	}
	if !waitFor(npmSoon, func() bool { return !alive(launcher) }) {
		t.Error("the launcher outlived its server")
	}
}

// npmHeldInSpawn is a module node loads before the launcher. It keeps the
// launcher inside the call that starts the server until the launcher's
// parent has changed, as a loaded machine does when it gives the launcher no
// processor from there until the server is up and npm was told to stop. It
// gives up after 20 seconds, longer than the case waits for the shell.
const npmHeldInSpawn = `const childProcess = require("node:child_process");
const { spawn } = childProcess;
childProcess.spawn = (...args) => {
  const parent = process.ppid;
  const child = spawn(...args);
  const never = new Int32Array(new SharedArrayBuffer(4));
  for (let i = 0; i < 2000 && process.ppid === parent; i++) Atomics.wait(never, 0, 0, 10);
  return child;
};
`

// TestNpmCLI_ShellGoneByTheTimeTheServerIsUp_StopsTheServer verifies that
// the launcher knows its parent before it starts the server. A server that
// answers is what a supervisor, and the stop check of release_packages
// validate-npm, takes as the sign that it can signal npx; a launcher that
// read its parent after starting the server could read whoever adopted it,
// which never changes, and leave the server running for good.
func TestNpmCLI_ShellGoneByTheTimeTheServerIsUp_StopsTheServer(t *testing.T) {
	requirePOSIXSignals(t)
	tree := newNpmTree(t)
	held := filepath.Join(tree.work, "held-in-spawn.js")
	writeFile(t, held, npmHeldInSpawn, 0o644)
	// Node splits NODE_OPTIONS at spaces outside double quotes, and inside them
	// a backslash escapes the next character, so a temporary directory whose
	// path has a space needs the quotes.
	preload := "--require=" + strconv.Quote(held)
	shell, server, launcher := tree.shellAroundTheLauncher(t, true, map[string]string{"NODE_OPTIONS": preload})
	tree.wantStoppedWithTheShell(t, shell, server, launcher)
}

// TestNpmCLI_ParentDiesOutsideNpm_LeavesTheServerRunning verifies that
// without npm's variables the parent watch stops nothing. The parent is then
// the client or a shell, and a server deliberately left running after it is
// not the launcher's to stop: the same server started directly would keep
// running too.
func TestNpmCLI_ParentDiesOutsideNpm_LeavesTheServerRunning(t *testing.T) {
	requirePOSIXSignals(t)
	tree := newNpmTree(t)
	shell, server, launcher := tree.shellAroundTheLauncher(t, false, nil)
	if err := shell.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signaling the shell: %v", err)
	}
	shell.wait(t, npmSoon)
	// Two and a half periods of the watch, which a launcher that wrongly
	// watched would have used to stop the server.
	time.Sleep(npmWatchPeriod * 5 / 2)
	if !alive(server) {
		t.Fatal("the server was stopped although nothing asked")
	}
	if logged := tree.logged(t); slices.Contains(logged, "TERM") {
		t.Errorf("the server was sent TERM: %q", logged)
	}
	if err := signalPID(launcher, syscall.SIGTERM); err != nil {
		t.Fatalf("signaling the launcher: %v", err)
	}
	if !waitFor(npmSoon, func() bool { return !alive(server) }) {
		t.Error("a SIGTERM to the launcher did not reach the server")
	}
}

// TestNpmCLI_ParentGoneOnWindows_LeavesTheServerToTheConsole verifies that
// on Windows the launcher does what it always did there, under npm too: the
// parent npm runs it under ending stops neither the launcher nor the server.
// Windows has no signal the launcher could pass on, Ctrl+C reaches the server
// through the console itself, and child.kill would end the server outright
// before its shutdown ran. A launcher that watched its parent here would end
// the server within a period of the watch.
func TestNpmCLI_ParentGoneOnWindows_LeavesTheServerToTheConsole(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the POSIX launcher forwards signals and watches its parent, which TestNpmCLI_ShellNpmRunsItThroughDies_StopsTheServer holds")
	}
	node := requireTool(t, "node")
	tree := newNpmTree(t)
	parentExe := filepath.Join(tree.work, "parent", "npm-parent.exe")
	copyStandin(t, parentExe, "npm-parent", "")
	parent := startBackground(t, []string{parentExe, node, tree.cli}, tree.env("wait", true, nil))
	server, launcher := tree.stubPIDs(t)
	if err := parent.cmd.Process.Kill(); err != nil {
		t.Fatalf("ending the parent: %v", err)
	}
	parent.wait(t, npmSoon)
	time.Sleep(npmWatchPeriod * 5 / 2)
	if !alive(server) {
		t.Error("the server was stopped when the parent npm ran the launcher under ended")
	}
	if !alive(launcher) {
		t.Error("the launcher ended with the parent npm ran it under")
	}
}

// TestNpmCLI_BinaryOrPackageMissing_IsReported verifies the two reports of a
// server the launcher cannot run.
func TestNpmCLI_BinaryOrPackageMissing_IsReported(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove func(t *testing.T, tree *npmTree)
		said   string
	}{
		{name: "a binary it cannot start", said: "gitlab-mcp-server: failed to start the binary:", remove: func(t *testing.T, tree *npmTree) {
			t.Helper()
			if runtime.GOOS == "windows" {
				// Windows runs a file by its name and its format, not by a
				// mode bit, so the binary is made a file that is no program.
				writeFile(t, tree.binary, "not a program\n", 0o644)
				return
			}
			if err := os.Chmod(tree.binary, 0o600); err != nil {
				t.Fatalf("clearing the execute bit: %v", err)
			}
		}},
		{name: "a platform package that is not installed", said: "package is not installed", remove: func(t *testing.T, tree *npmTree) {
			t.Helper()
			if err := os.RemoveAll(tree.platformDir); err != nil {
				t.Fatalf("removing the platform package: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newNpmTree(t)
			tc.remove(t, tree)
			res := tree.runCLI(t, tree.env("exit", false, map[string]string{"STUB_CODE": "0"}))
			if res.code != 1 {
				t.Errorf("exit %d, want 1: %s", res.code, res.stderr)
			}
			if !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
		})
	}
}
