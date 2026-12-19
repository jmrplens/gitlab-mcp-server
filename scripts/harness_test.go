// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// harness_test.go holds what every suite of the package shares: the
// repository root the programs are read from, the operating systems each
// suite is built on, the stand-in dispatch TestMain runs instead of the tests
// when a wrapper or a copy of the binary names a role, and the helpers that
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
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// standinArg is the first argument a stand-in wrapper hands the test binary,
// which no flag of go test's can be.
const standinArg = "__scripts_standin__"

// standinSuffix names the file beside a copy of the test binary that says
// which role the copy plays and with what configuration, one line each. A
// copy is how a stand-in is made where no shell can run a wrapper, which is
// Windows: the program under test runs the copy by the tool's own name, and
// the copy reads its role from beside itself.
const standinSuffix = ".standin"

// standins are the roles the test binary can play, each registered by the
// suite that uses it. A role is handed the configuration its wrapper was
// written with and the arguments the program under test gave the stand-in,
// and returns the exit status.
var standins = map[string]func(config string, args []string) int{}

// TestMain runs a stand-in's role when a wrapper or a copy started the test
// binary as one, and the tests otherwise.
func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == standinArg {
		os.Exit(playRole(os.Args[2], os.Args[3], os.Args[4:]))
	}
	if self, err := os.Executable(); err == nil {
		if data, readErr := os.ReadFile(self + standinSuffix); readErr == nil {
			role, config, _ := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n")
			os.Exit(playRole(role, config, os.Args[1:]))
		}
	}
	os.Exit(m.Run())
}

// playRole runs one stand-in role and returns its exit status.
func playRole(name, config string, args []string) int {
	role, ok := standins[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "stand-in: unknown role %s\n", name)
		return 1
	}
	return role(config, args)
}

// suiteOS is the set of operating systems a test file is built on, and why
// it is not built on the others.
type suiteOS struct {
	goos   []string
	reason string
}

// everyOS is a file built wherever the package is.
var everyOS = []string{"darwin", "linux", "windows"}

// suites declares, for every test file of the package, the operating systems
// its program runs on, which are the ones it is built on, and why it is
// built on no other. A program that is a POSIX shell script is tested where
// such a script runs as it is: on Windows it needs Git Bash or WSL, which is
// not where any of its users run it.
var suites = map[string]suiteOS{
	"bash32_test.go":          {goos: everyOS},
	"harness_test.go":         {goos: everyOS},
	"release_fixture_test.go": {goos: everyOS},
	"npm_launcher_test.go":    {goos: everyOS},
	"harness_unix_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "the helpers of the POSIX suites: /bin/sh stand-in wrappers and the tools those suites reach for",
	},
	"process_unix_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "the POSIX half of the process helpers the npm launcher suite reads",
	},
	"process_linux_test.go": {
		goos:   []string{"linux"},
		reason: "reads /proc, which only Linux keeps in this form",
	},
	"process_ps_test.go": {
		goos:   []string{"darwin"},
		reason: "asks ps(1) what /proc answers on Linux",
	},
	"process_windows_test.go": {
		goos:   []string{"windows"},
		reason: "the Windows half of the process helpers the npm launcher suite reads",
	},
	"install_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/install.sh is the installer of Linux and macOS; Windows has scripts/install.ps1",
	},
	"install_ps1_test.go": {
		goos:   []string{"windows"},
		reason: "scripts/install.ps1 installs the Windows binary and reads the Windows processor architecture",
	},
	"mcpb_launch_sh_test.go": {
		goos:   []string{"linux"},
		reason: "mcpb/linux/launch.sh is the Linux entry point of the Claude Desktop bundle",
	},
	"ensure_playwright_chromium_sh_test.go": {
		goos:   []string{"linux"},
		reason: "scripts/ensure-playwright-chromium.sh drives apt, dpkg and sudo on an ubuntu runner",
	},
	"fetch_release_assets_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/fetch-release-assets.sh is a bash script",
	},
	"smoke_test_image_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/smoke-test-image.sh is a bash script",
	},
	"publish_npm_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/publish-npm.sh is a bash script",
	},
	"publish_nuget_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/publish-nuget.sh is a bash script",
	},
	"publish_pypi_sh_test.go": {
		goos:   []string{"darwin", "linux"},
		reason: "scripts/publish-pypi.sh is a bash script",
	},
}

// testFiles lists the test files of the package and fails the test unless
// harness_test.go is among them, which it is only when the test runs in
// scripts/.
func testFiles(t *testing.T) []string {
	t.Helper()
	names, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("listing the test files: %v", err)
	}
	if !slices.Contains(names, "harness_test.go") {
		t.Fatalf("the test files listed, %v, leave out harness_test.go, so the test is not running in scripts/", names)
	}
	return names
}

// TestHarness_EveryTestFile_IsBuiltOnTheSystemsItDeclares fails on a test
// file of this package that go test builds on a system its declaration does
// not name, or leaves out on one it does. Go reads the segment of a file name
// before _test.go as a build constraint when it names an operating system or
// an architecture, so the npm launcher's suite, once named after cli.js as
// npm_cli_js_test.go, was built for GOOS=js alone and, with its linux
// constraint, on no platform at all: its tests never ran, and go vet and
// golangci-lint skipped it too. Both architectures the runners and the
// release binaries use are asked on each system, so a name ending in one of
// them is caught on the other's runner as well, and a file nobody declared
// fails here rather than running wherever its constraint happens to allow.
func TestHarness_EveryTestFile_IsBuiltOnTheSystemsItDeclares(t *testing.T) {
	names := testFiles(t)
	for _, name := range names {
		if _, ok := suites[name]; !ok {
			t.Errorf("%s declares no operating systems in suites; add it with the ones its program runs on", name)
		}
	}
	for declared := range suites {
		if !slices.Contains(names, declared) {
			t.Errorf("suites declares %s, which is not a test file of scripts/", declared)
		}
	}
	for _, goos := range everyOS {
		for _, arch := range []string{"amd64", "arm64"} {
			t.Run(goos+"/"+arch, func(t *testing.T) {
				assertBuiltAsDeclared(t, goos, arch, names)
			})
		}
	}
}

// assertBuiltAsDeclared fails the test for each declared file of names that
// go test builds on goos/arch when its declaration leaves goos out, or
// leaves out when the declaration names it.
func assertBuiltAsDeclared(t *testing.T, goos, arch string, names []string) {
	t.Helper()
	ctx := build.Default
	ctx.GOOS = goos
	ctx.GOARCH = arch
	for _, name := range names {
		decl, ok := suites[name]
		if !ok {
			continue
		}
		built, err := ctx.MatchFile(".", name)
		if err != nil {
			t.Fatalf("reading the build constraints of %s: %v", name, err)
		}
		if want := slices.Contains(decl.goos, goos); built != want {
			t.Errorf("go test builds %s on %s/%s: %v, and its declaration says %v; make the //go:build line and the name match the declaration", name, goos, arch, built, want)
		}
	}
}

// TestHarness_SuitesThisSystemLeavesOut_SayWhy names, one skip each, the
// suites go test does not build on the system it runs on, with the reason
// their declaration gives. Without it a package whose suites are all
// constrained away reports "no test files" and passes, which is what every
// run on macOS and Windows reported before the suites declared their
// systems.
func TestHarness_SuitesThisSystemLeavesOut_SayWhy(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(suites)) {
		decl := suites[name]
		if slices.Contains(decl.goos, runtime.GOOS) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Skipf("not built on %s: %s (built on %s)", runtime.GOOS, decl.reason, strings.Join(decl.goos, ", "))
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

// copyStandin makes path a copy of the test binary that plays role with
// config, for a system with no shell to run a wrapper: the program under
// test runs the copy as the tool itself, and TestMain finds the role in the
// file beside it. path carries whatever extension the system runs a program
// by.
func copyStandin(t *testing.T, path, role, config string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("finding the test binary: %v", err)
	}
	copyFile(t, self, path, 0o755)
	writeFile(t, path+standinSuffix, role+"\n"+config+"\n", 0o644)
}

// environ returns the environment of this process with set laid over it and
// every name drop matches removed, as KEY=VALUE pairs in a fixed order. On
// Windows a name is the same whatever its case, so a name of set replaces
// the inherited one however that is spelled: Path, as Windows spells it,
// would otherwise sort after PATH and win.
func environ(set map[string]string, drop func(name string) bool) []string {
	env := map[string]string{}
	for _, pair := range os.Environ() {
		name, value, _ := strings.Cut(pair, "=")
		if drop != nil && drop(name) {
			continue
		}
		if runtime.GOOS == "windows" && slices.ContainsFunc(slices.Collect(maps.Keys(set)), func(key string) bool { return strings.EqualFold(key, name) }) {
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
