// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// mcpb_launch_sh_test.go tests mcpb/linux/launch.sh, the Linux entry point
// of the Claude Desktop bundle.
//
// The bundle's linux override runs
// `/bin/sh ${__dirname}/server/linux/launch.sh`, and the launcher chooses
// between the two Linux release binaries by `uname -m`. Claude Desktop reads
// the server's stdout as JSON-RPC and stops a server by signaling the one
// PID it spawned, so what matters is narrow and exact: the right binary runs,
// nothing but the server writes to stdout, a refusal is explained on stderr,
// and the launcher's PID becomes the server's.
//
// Each case lays out an extension directory the way Desktop extracts one,
// with a space in its path, puts stub binaries beside the real launcher and a
// stub `uname` on a curated PATH, and runs it from an unrelated working
// directory, since Desktop gives a binary-type server no working directory of
// its own.
//
// A busybox built with standalone applets runs its own `uname` and `chmod`
// whatever PATH says, so no stub on PATH reaches the launcher under it.
// Ubuntu's busybox-static package is built that way, and it is the busybox
// GitHub's ubuntu-24.04 runner carries, while Debian's busybox package looks
// commands up on PATH. Each shell is therefore asked once whether a stub
// reaches it. Under one that ignores the stub, a case that needs it asserts
// what the launcher does with the real command instead: it picks the binary
// for the machine the test runs on. The two cases that cannot be put that
// way, an unsupported machine type and a chmod that fails, are skipped for
// that shell alone, with the reason. The other shells still run them.

package scripts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// mcpbBinaries are the two Linux release binaries by architecture.
var mcpbBinaries = map[string]string{
	"amd64": "gitlab-mcp-server-linux-amd64",
	"arm64": "gitlab-mcp-server-linux-arm64",
}

// mcpbMachines are the binary the launcher picks for each `uname -m`
// answer, as its case says.
var mcpbMachines = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}

// mcpbStub stands in for a release binary. It reports who it is and what it
// was given on stderr, records its PID for the identity case, and touches
// stdout only in the mode that stands for a server answering on it.
const mcpbStub = `#!/bin/sh
printf 'stub %s\n' "${0##*/}" >&2
for a in "$@"; do
  printf 'arg=[%s]\n' "$a" >&2
done
if [ -n "${STUB_PID_FILE:-}" ]; then
  printf '%s\n' "$$" > "$STUB_PID_FILE"
fi
case "${STUB_MODE:-}" in
  echo)
    IFS= read -r line
    printf '%s\n' "$line"
    ;;
  wait)
    IFS= read -r line
    ;;
esac
exit 0
`

// mcpbShell is one shell the launcher may run under.
type mcpbShell struct {
	name string
	argv []string
}

// mcpbShells returns /bin/sh, dash, busybox sh and bash --posix, whichever
// are installed. /bin/sh comes first since Desktop uses it.
func mcpbShells() []mcpbShell {
	found := []mcpbShell{{name: "sh", argv: []string{"/bin/sh"}}}
	if dash, err := exec.LookPath("dash"); err == nil {
		found = append(found, mcpbShell{name: "dash", argv: []string{dash}})
	}
	if busybox, err := exec.LookPath("busybox"); err == nil {
		found = append(found, mcpbShell{name: "busybox", argv: []string{busybox, "sh"}})
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		found = append(found, mcpbShell{name: "bash-posix", argv: []string{bash, "--posix"}})
	}
	return found
}

// mcpbProbes keeps the answer of honoursPath per shell and command.
var mcpbProbes sync.Map

// honoursPath reports whether shell runs the command PATH names rather than
// an applet of its own. It depends on how the shell was built, so it is asked
// once per shell and command and the answer kept.
func honoursPath(t *testing.T, shell mcpbShell, command string) bool {
	t.Helper()
	key := strings.Join(shell.argv, " ") + "\x00" + command
	if answer, ok := mcpbProbes.Load(key); ok {
		return answer.(bool)
	}
	probe := t.TempDir()
	writeFile(t, filepath.Join(probe, command), "#!/bin/sh\necho path-stub\n", 0o755)
	res := run(t, invocation{argv: append(append([]string{}, shell.argv...), "-c", command), env: []string{"PATH=" + probe}, timeout: 30 * time.Second})
	answer := res.stdout == "path-stub\n"
	mcpbProbes.Store(key, answer)
	return answer
}

// mcpbHostArch is the binary the launcher picks for the machine this test
// runs on, or "" when it has no Linux binary.
func mcpbHostArch() string {
	var name syscall.Utsname
	if err := syscall.Uname(&name); err != nil {
		return ""
	}
	var machine strings.Builder
	for _, c := range name.Machine {
		if c == 0 {
			break
		}
		machine.WriteByte(byte(c)) //nolint:gosec // G115: utsname holds the kernel's bytes as int8, and the conversion gives each one back unchanged
	}
	return mcpbMachines[machine.String()]
}

// mcpbTree is one extension directory and the curated PATH.
type mcpbTree struct {
	work, linuxDir, launcher, bin, cwd, pidFile string
}

// newMcpbTree lays out the extension the way Desktop extracts one.
func newMcpbTree(t *testing.T) *mcpbTree {
	t.Helper()
	work := t.TempDir()
	// Desktop's own extension directory is
	// ~/.config/Claude/Claude Extensions/<id>, with a space in it.
	linuxDir := filepath.Join(work, "Claude Extensions", "local.mcpb.fixture.gitlab-mcp-server", "server", "linux")
	tree := &mcpbTree{
		work:     work,
		linuxDir: linuxDir,
		launcher: filepath.Join(linuxDir, "launch.sh"),
		bin:      filepath.Join(work, "bin"),
		cwd:      filepath.Join(work, "elsewhere"),
		pidFile:  filepath.Join(work, "server.pid"),
	}
	// Read permission only: /bin/sh runs it, so no execute bit is needed.
	copyFile(t, rootPath(t, "mcpb", "linux", "launch.sh"), tree.launcher, 0o644)
	for _, name := range mcpbBinaries {
		tree.writeStub(t, name, 0o755)
	}
	writeFile(t, filepath.Join(tree.bin, "uname"), "#!/bin/sh\nprintf '%s\\n' \"$STUB_MACHINE\"\n", 0o755)
	chmod, err := exec.LookPath("chmod")
	if err != nil {
		t.Fatalf("chmod must be on PATH to build the fixture: %v", err)
	}
	if err = os.Symlink(chmod, filepath.Join(tree.bin, "chmod")); err != nil {
		t.Fatalf("linking chmod: %v", err)
	}
	if err = os.MkdirAll(tree.cwd, 0o750); err != nil {
		t.Fatalf("creating %s: %v", tree.cwd, err)
	}
	return tree
}

// writeStub writes a stub binary with mode and returns its path.
func (m *mcpbTree) writeStub(t *testing.T, name string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(m.linuxDir, name)
	writeFile(t, path, mcpbStub, mode)
	return path
}

// env is the launcher's whole environment.
func (m *mcpbTree) env(machine string, extra ...string) []string {
	return append([]string{"PATH=" + m.bin, "STUB_MACHINE=" + machine, "STUB_PID_FILE=" + m.pidFile}, extra...)
}

// archFor returns the binary the launcher should pick under shell when the
// stub answers machine. A shell that ignores the stub asks the real uname,
// so the answer is the machine this test runs on; it skips when that machine
// has no Linux binary.
func archFor(t *testing.T, shell mcpbShell, machine string) string {
	t.Helper()
	if honoursPath(t, shell, "uname") {
		return mcpbMachines[machine]
	}
	arch := mcpbHostArch()
	if arch == "" {
		t.Skip("this shell runs its own uname, and this machine has no Linux binary")
	}
	return arch
}

// mcpbLaunch is how one case runs the launcher.
type mcpbLaunch struct {
	args     []string
	stdin    string
	cwd      string
	launcher string
	env      []string
}

// launch runs the launcher under shell.
func (m *mcpbTree) launch(t *testing.T, shell mcpbShell, machine string, opts mcpbLaunch) result {
	t.Helper()
	// Every run starts without a PID file, so one a previous subtest left
	// behind cannot pass for this run's server.
	if err := os.Remove(m.pidFile); err != nil && !os.IsNotExist(err) {
		t.Fatalf("removing the PID file: %v", err)
	}
	launcher, cwd := opts.launcher, opts.cwd
	if launcher == "" {
		launcher = m.launcher
	}
	if cwd == "" {
		cwd = m.cwd
	}
	argv := append(append(append([]string{}, shell.argv...), launcher), opts.args...)
	return run(t, invocation{argv: argv, env: m.env(machine, opts.env...), dir: cwd, stdin: strings.NewReader(opts.stdin), timeout: 30 * time.Second})
}

// TestMcpbLaunch_Machine_SelectsItsBinary verifies the choice by uname -m,
// with every argument passed on and nothing written to stdout.
func TestMcpbLaunch_Machine_SelectsItsBinary(t *testing.T) {
	for _, shell := range mcpbShells() {
		for _, machine := range []string{"x86_64", "amd64", "aarch64", "arm64"} {
			t.Run(shell.name+"/"+machine, func(t *testing.T) {
				tree := newMcpbTree(t)
				want := archFor(t, shell, machine)
				res := tree.launch(t, shell, machine, mcpbLaunch{args: []string{"--version", "two words", ""}})
				if res.code != 0 {
					t.Fatalf("exit %d: %s", res.code, res.stderr)
				}
				if res.stdout != "" {
					t.Errorf("the launcher wrote to stdout: %q", res.stdout)
				}
				other := mcpbBinaries["amd64"]
				if want == "amd64" {
					other = mcpbBinaries["arm64"]
				}
				if !strings.Contains(res.stderr, "stub "+mcpbBinaries[want]+"\n") || strings.Contains(res.stderr, other) {
					t.Errorf("the launcher did not run %s alone: %s", mcpbBinaries[want], res.stderr)
				}
				if !strings.Contains(res.stderr, "arg=[--version]\narg=[two words]\narg=[]\n") {
					t.Errorf("the arguments did not reach the server: %s", res.stderr)
				}
			})
		}
	}
}

// TestMcpbLaunch_UnsupportedMachine_IsRefusedOnStderr verifies the refusal
// of a machine type with no binary.
func TestMcpbLaunch_UnsupportedMachine_IsRefusedOnStderr(t *testing.T) {
	for _, shell := range mcpbShells() {
		for _, machine := range []string{"riscv64", "armv7l", "i686", ""} {
			t.Run(shell.name+"/"+machine, func(t *testing.T) {
				if !honoursPath(t, shell, "uname") {
					t.Skipf("%s runs its own uname, so no machine type but the real one reaches the launcher", shell.name)
				}
				tree := newMcpbTree(t)
				tree.assertRefused(t, tree.launch(t, shell, machine, mcpbLaunch{}), machine)
			})
		}
	}
}

// assertRefused holds res to a refusal of machine: a failing status, an
// explanation on stderr naming the machine type, and no binary run.
func (m *mcpbTree) assertRefused(t *testing.T, res result, machine string) {
	t.Helper()
	if res.code == 0 {
		t.Error("exit 0")
	}
	if res.stdout != "" {
		t.Errorf("a refusal reached stdout: %q", res.stdout)
	}
	if !strings.Contains(res.stderr, `machine type "`+machine+`"`) {
		t.Errorf("stderr does not name the machine type: %s", res.stderr)
	}
	if strings.Contains(res.stderr, "stub ") {
		t.Error("a binary ran on a refusal")
	}
	if _, err := os.Stat(m.pidFile); err == nil {
		t.Error("a binary ran on a refusal")
	}
}

// TestMcpbLaunch_MissingExecuteBit_IsRestored verifies that the launcher
// makes a binary unpacked without its execute bit executable.
func TestMcpbLaunch_MissingExecuteBit_IsRestored(t *testing.T) {
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			tree := newMcpbTree(t)
			want := archFor(t, shell, "x86_64")
			path := tree.writeStub(t, mcpbBinaries[want], 0o644)
			res := tree.launch(t, shell, "x86_64", mcpbLaunch{})
			if res.code != 0 || res.stdout != "" || !strings.Contains(res.stderr, "stub "+mcpbBinaries[want]+"\n") {
				t.Errorf("exit %d, stdout %q: %s", res.code, res.stdout, res.stderr)
			}
			if info, err := os.Stat(path); err != nil || info.Mode()&0o100 == 0 {
				t.Errorf("the execute bit was not restored: %v", err)
			}
		})
	}
}

// TestMcpbLaunch_FailedChmod_IsReportedOnStderr verifies the report of a
// chmod that fails.
func TestMcpbLaunch_FailedChmod_IsReportedOnStderr(t *testing.T) {
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			if !honoursPath(t, shell, "chmod") || !honoursPath(t, shell, "uname") {
				t.Skipf("%s runs its own chmod and uname, so the failing chmod stub never reaches the launcher", shell.name)
			}
			tree := newMcpbTree(t)
			if err := os.Remove(filepath.Join(tree.bin, "chmod")); err != nil {
				t.Fatalf("removing chmod: %v", err)
			}
			writeFile(t, filepath.Join(tree.bin, "chmod"), "#!/bin/sh\necho 'chmod: fixture refusal' >&2\nexit 1\n", 0o755)
			tree.writeStub(t, mcpbBinaries["arm64"], 0o644)
			res := tree.launch(t, shell, "aarch64", mcpbLaunch{})
			if res.code != 126 {
				t.Errorf("exit %d, want 126: %s", res.code, res.stderr)
			}
			if res.stdout != "" {
				t.Errorf("a failure reached stdout: %q", res.stdout)
			}
			for _, said := range []string{"chmod: fixture refusal", "is not executable and chmod failed"} {
				if !strings.Contains(res.stderr, said) {
					t.Errorf("stderr does not say %q: %s", said, res.stderr)
				}
			}
			if strings.Contains(res.stderr, "stub ") {
				t.Error("a binary ran")
			}
		})
	}
}

// TestMcpbLaunch_MissingBinary_IsReportedOnStderr verifies the report of a
// binary the extension does not hold.
func TestMcpbLaunch_MissingBinary_IsReportedOnStderr(t *testing.T) {
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			tree := newMcpbTree(t)
			want := archFor(t, shell, "x86_64")
			if err := os.Remove(filepath.Join(tree.linuxDir, mcpbBinaries[want])); err != nil {
				t.Fatalf("removing the binary: %v", err)
			}
			res := tree.launch(t, shell, "x86_64", mcpbLaunch{})
			if res.code != 127 {
				t.Errorf("exit %d, want 127: %s", res.code, res.stderr)
			}
			if res.stdout != "" {
				t.Errorf("a failure reached stdout: %q", res.stdout)
			}
			if said := mcpbBinaries[want] + " is missing from the extension"; !strings.Contains(res.stderr, said) {
				t.Errorf("stderr does not say %q: %s", said, res.stderr)
			}
		})
	}
}

// TestMcpbLaunch_RelativeName_RunsFromItsOwnDirectory verifies the launcher
// run by its relative name from its own directory.
func TestMcpbLaunch_RelativeName_RunsFromItsOwnDirectory(t *testing.T) {
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			tree := newMcpbTree(t)
			want := archFor(t, shell, "arm64")
			res := tree.launch(t, shell, "arm64", mcpbLaunch{cwd: tree.linuxDir, launcher: "launch.sh"})
			if res.code != 0 || res.stdout != "" || !strings.Contains(res.stderr, "stub "+mcpbBinaries[want]+"\n") {
				t.Errorf("exit %d, stdout %q: %s", res.code, res.stdout, res.stderr)
			}
		})
	}
}

// TestMcpbLaunch_StdinAndStdout_AreHandedToTheServer verifies that the
// server reads the client's request and answers on stdout.
func TestMcpbLaunch_StdinAndStdout_AreHandedToTheServer(t *testing.T) {
	const request = "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			tree := newMcpbTree(t)
			res := tree.launch(t, shell, "x86_64", mcpbLaunch{stdin: request, env: []string{"STUB_MODE=echo"}})
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			if res.stdout != request {
				t.Errorf("stdout = %q, want the request echoed", res.stdout)
			}
		})
	}
}

// TestMcpbLaunch_Server_TakesOverTheLauncherPID verifies that the launcher
// execs the server rather than starting a child: the PID Desktop spawned is
// the server, and the signal Desktop sends to that PID ends it.
func TestMcpbLaunch_Server_TakesOverTheLauncherPID(t *testing.T) {
	for _, shell := range mcpbShells() {
		t.Run(shell.name, func(t *testing.T) {
			tree := newMcpbTree(t)
			server := tree.startWaiting(t, shell)
			recorded := waitFor(10*time.Second, func() bool {
				return strings.HasSuffix(readFile(t, tree.pidFile), "\n")
			})
			if !recorded {
				t.Fatalf("the stub never started: %s", server.stderr.String())
			}
			pid, err := strconv.Atoi(strings.TrimSpace(readFile(t, tree.pidFile)))
			if err != nil || pid != server.cmd.Process.Pid {
				t.Fatalf("the server runs as %d (%v), the launcher was %d", pid, err, server.cmd.Process.Pid)
			}
			if err = server.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatalf("signaling the server: %v", err)
			}
			select {
			case err = <-server.done:
				server.waited = true
			case <-time.After(10 * time.Second):
				t.Fatal("the server outlived the SIGTERM")
			}
			_, signal := ending(t, server.cmd.ProcessState, err)
			if signal != syscall.SIGTERM {
				t.Errorf("the server ended with %v, want death by SIGTERM", server.cmd.ProcessState)
			}
			if server.stdout.Len() != 0 {
				t.Errorf("stdout = %q", server.stdout.String())
			}
		})
	}
}

// mcpbRunning is a launcher started under a shell and left running.
type mcpbRunning struct {
	cmd            *exec.Cmd
	stdout, stderr *bytes.Buffer
	// done receives what cmd.Wait returned; waited records that the test
	// took it, so the cleanup does not wait a second time.
	done   chan error
	waited bool
}

// startWaiting starts the launcher under shell with a stub that waits for
// its stdin to close, and registers a cleanup that kills whatever the test
// did not end itself.
func (m *mcpbTree) startWaiting(t *testing.T, shell mcpbShell) *mcpbRunning {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), shell.argv[0], append(append([]string{}, shell.argv[1:]...), m.launcher)...) //nolint:gosec // G204: the shell and the launcher are what the test runs
	cmd.Env = m.env("x86_64", "STUB_MODE=wait")
	cmd.Dir = m.cwd
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("opening stdin: %v", err)
	}
	running := &mcpbRunning{cmd: cmd, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, done: make(chan error, 1)}
	cmd.Stdout, cmd.Stderr = running.stdout, running.stderr
	if err = cmd.Start(); err != nil {
		t.Fatalf("starting the launcher: %v", err)
	}
	go func() { running.done <- cmd.Wait() }()
	t.Cleanup(func() {
		if !running.waited {
			_ = cmd.Process.Kill()
			_ = stdin.Close()
			<-running.done
		}
	})
	return running
}

// TestMcpbLaunch_Launcher_PassesShellcheckAsPOSIXSh runs shellcheck on the
// launcher as a POSIX sh script.
func TestMcpbLaunch_Launcher_PassesShellcheckAsPOSIXSh(t *testing.T) {
	shellcheck := requireTool(t, "shellcheck")
	res := run(t, invocation{argv: []string{shellcheck, "--shell=sh", rootPath(t, "mcpb", "linux", "launch.sh")}, env: os.Environ()})
	if res.code != 0 {
		t.Errorf("shellcheck: %s", res.output())
	}
}
