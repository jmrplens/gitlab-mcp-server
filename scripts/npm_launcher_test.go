// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// npm_launcher_test.go tests npm/gitlab-mcp-server/cli.js, the launcher the
// npm package runs. It is not named after cli.js as the other suites are
// named after their script: Go would read the js of npm_cli_js_test.go as
// GOOS=js and build the file on no platform this package is built for.
//
// The launcher resolves the platform package's binary and runs it with stdio
// inherited, so a client talking MCP to the launcher is talking to the
// server. What it owes the client beyond that is narrow and exact: argv
// reaches the server unchanged, the server's exit code or terminating signal
// comes back as the launcher's own, a signal sent to the launcher reaches the
// server, and under npm, whose shell swallows the signal a supervisor sends
// npx, the launcher notices its parent going and stops the server itself. Up
// to 3.1.0 it did none of the signal half: it waited in spawnSync, where no
// handler can run, so a SIGTERM ended the launcher and left the server
// running.
//
// Each case lays out the launcher in a node_modules tree beside a platform
// package whose binary is a stand-in shell script. The stand-in records its
// own PID and its parent's, the arguments it was given and every signal it
// traps, so the cases read what the server saw rather than what the launcher
// printed. What the launcher holds here is POSIX behavior: on Windows it
// forwards nothing and watches nothing.

package scripts

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// npmStub stands in for the server binary. It writes its PID and its
// parent's, then one line per argument and one per signal it traps, to the
// files the case names, and behaves as STUB_MODE says: exit with a code, die
// by a signal, or wait until a signal arrives.
const npmStub = `#!/bin/sh
printf '%s %s\n' "$$" "$PPID" > "$STUB_PIDS.tmp" && mv "$STUB_PIDS.tmp" "$STUB_PIDS"
for a in "$@"; do
  printf 'arg=[%s]\n' "$a" >> "$STUB_LOG"
done
trap 'echo TERM >> "$STUB_LOG"; exit 0' TERM
trap 'echo INT >> "$STUB_LOG"; exit 0' INT
trap 'echo HUP >> "$STUB_LOG"; exit 0' HUP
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

// How long a case waits for something the launcher should do at once, and
// for the parent watch, which checks once a second.
const (
	npmSoon        = 5 * time.Second
	npmWatchPeriod = time.Second
)

// alive reports whether pid is a process that runs: false for one that is
// gone or waits only to be reaped.
func alive(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return false
	}
	_, selfErr := os.Stat("/proc/self/stat")
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return aliveByStat(string(data), err, selfErr == nil)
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

// npmTree is one node_modules tree with the launcher and a platform package.
type npmTree struct {
	work, cli, platformDir, binary, log, pids string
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
	tree.binary = filepath.Join(tree.platformDir, "gitlab-mcp-server")
	copyFile(t, rootPath(t, "npm", "gitlab-mcp-server", "cli.js"), tree.cli, 0o644)
	writeFile(t, tree.binary, npmStub, 0o755)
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
	return environ(set, func(name string) bool { return strings.HasPrefix(name, "npm_") })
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
		_ = syscall.Kill(server, syscall.SIGKILL)
		_ = syscall.Kill(parent, syscall.SIGKILL)
	})
	return server, parent
}

// background is a process a case started and waits for.
type background struct {
	cmd  *exec.Cmd
	done chan error
}

// startBackground starts argv in a session of its own, so a signal sent to
// the test's process group does not reach it, and kills it when the test
// ends if it is still running.
func startBackground(t *testing.T, argv, env []string) *background {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec,noctx // G204: running the program under test is what the test is for; the cleanup below kills it, and a context would kill it before the case had read how it ended
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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

// runCLI runs the launcher to its end.
func (n *npmTree) runCLI(t *testing.T, env []string, args ...string) result {
	t.Helper()
	node := requireTool(t, "node")
	return run(t, invocation{argv: append([]string{node, n.cli}, args...), env: env, timeout: 2 * npmSoon})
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

// TestNpmCLI_ServerKilledBySignal_KillsTheLauncherWithIt verifies that the
// launcher dies by the signal that ended the server. SIGTERM is one the
// launcher listens for, so the case fails if the launcher re-raises it
// without first removing its own handler: it would catch the signal and exit
// 143 instead of dying by it.
func TestNpmCLI_ServerKilledBySignal_KillsTheLauncherWithIt(t *testing.T) {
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
// it, as npm does, and returns the shell, the server's PID and the
// launcher's.
func (n *npmTree) shellAroundTheLauncher(t *testing.T, npm bool) (shell *background, server, launcher int) {
	t.Helper()
	node := requireTool(t, "node")
	shell = startBackground(t, []string{"/bin/sh", "-c", shellQuote(node) + ` "$0"; :`, n.cli}, n.env("wait", npm, nil))
	server, launcher = n.stubPIDs(t)
	return shell, server, launcher
}

// TestNpmCLI_ShellNpmRunsItThroughDies_StopsTheServer verifies the parent
// watch under npm.
func TestNpmCLI_ShellNpmRunsItThroughDies_StopsTheServer(t *testing.T) {
	tree := newNpmTree(t)
	shell, server, launcher := tree.shellAroundTheLauncher(t, true)
	if err := shell.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signaling the shell: %v", err)
	}
	shell.wait(t, npmSoon)
	if !waitFor(npmWatchPeriod+npmSoon, func() bool { return !alive(server) }) {
		t.Fatal("the server outlived the shell it was started under")
	}
	if logged := tree.logged(t); !slices.Contains(logged, "TERM") {
		t.Errorf("the server logged %q, not the TERM the launcher should send", logged)
	}
	if !waitFor(npmSoon, func() bool { return !alive(launcher) }) {
		t.Error("the launcher outlived its server")
	}
}

// TestNpmCLI_ParentDiesOutsideNpm_LeavesTheServerRunning verifies that
// without npm's variables the parent watch stops nothing. The parent is then
// the client or a shell, and a server deliberately left running after it is
// not the launcher's to stop: the same server started directly would keep
// running too.
func TestNpmCLI_ParentDiesOutsideNpm_LeavesTheServerRunning(t *testing.T) {
	tree := newNpmTree(t)
	shell, server, launcher := tree.shellAroundTheLauncher(t, false)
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
	if err := syscall.Kill(launcher, syscall.SIGTERM); err != nil {
		t.Fatalf("signaling the launcher: %v", err)
	}
	if !waitFor(npmSoon, func() bool { return !alive(server) }) {
		t.Error("a SIGTERM to the launcher did not reach the server")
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
