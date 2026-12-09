// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// ensure_playwright_chromium_sh_test.go tests
// scripts/ensure-playwright-chromium.sh, the Chromium step of both site
// builds.
//
// The site build renders its Mermaid diagrams with Playwright's Chromium, and
// the step that prepared it used to be `playwright install --with-deps
// chromium`, which ran apt-get update and install on every run. On 2026-10-07
// an apt run that never ended took three CI site build jobs to their
// 20-minute timeout with every cache hit. The script installs the browser
// alone, launches it, and goes to apt (through `playwright install-deps`)
// only when the launch fails, each attempt under timeout(1).
//
// These cases drive the real script against a stand-in pnpm, node and sudo
// placed first on PATH, each of them this test binary. The stand-in pnpm
// answers `playwright install chromium` as each case tells it to (succeed,
// fail, or hang until something kills it). The stand-in node is both the
// launch check and Playwright's CLI: as the CLI it answers `install-deps
// chromium` the same way, and an install-deps that succeeds leaves a marker
// standing for the libraries it installed; as the launch check it launches
// when the case says so or once that marker exists. The stand-in sudo records
// what it was asked to run and runs it, the stand-in dpkg records the repair
// the script runs before a retry, and apt and apt-get are tripwires, because
// nothing but install-deps may reach apt. What is asserted is which calls
// were made, in what order and as whom, the exit status, the annotations a
// run prints, and how long a run whose apt hangs takes to fail. The bounds
// are shortened through the variables the script reads, and the defaults CI
// uses are held against the step caps the two workflows give the step.

package scripts

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The two calls the script makes to Playwright.
var (
	chromiumInstallBrowser = []string{"exec", "playwright", "install", "chromium"}
	chromiumInstallDeps    = []string{"node_modules/playwright/cli.js", "install-deps", "chromium"}
)

// chromiumHang is how long a stand-in told to hang sleeps, far past every
// bound a case sets.
const chromiumHang = 120 * time.Second

// chromiumCall is one call a stand-in recorded.
type chromiumCall struct {
	Tool string   `json:"tool"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

func init() {
	standins["chromium-pnpm"] = chromiumPnpm
	standins["chromium-node"] = chromiumNode
	standins["chromium-sudo"] = chromiumSudo
	standins["chromium-dpkg"] = chromiumDpkg
	standins["chromium-tripwire"] = chromiumTripwire
	standins["chromium-id"] = chromiumID
}

// chromiumRecord appends one call to STUB_STATE/calls.jsonl.
func chromiumRecord(tool string, args []string) {
	cwd, _ := os.Getwd()
	line, err := json.Marshal(chromiumCall{Tool: tool, Argv: args, Cwd: cwd})
	if err == nil {
		var log *os.File
		log, err = os.OpenFile(filepath.Join(os.Getenv("STUB_STATE"), "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G703: STUB_STATE is the scratch directory the test that started this stand-in created
		if err == nil {
			_, err = log.Write(append(line, '\n'))
			err = closeAfter(log, err)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "stand-in %s: recording the call: %v\n", tool, err)
		os.Exit(99)
	}
}

// chromiumBehave hangs, fails with status or succeeds, as behavior says.
func chromiumBehave(behavior string, status int) int {
	switch behavior {
	case "hang":
		time.Sleep(chromiumHang)
		return 0
	case "ok":
		return 0
	}
	return status
}

// chromiumPnpm answers `pnpm exec playwright install chromium` as
// STUB_BROWSER says: ok, fail or hang.
func chromiumPnpm(_ string, args []string) int {
	chromiumRecord("pnpm", args)
	if !slices.Equal(args, chromiumInstallBrowser) {
		fmt.Fprintln(os.Stderr, "unexpected pnpm call: "+strings.Join(args, " "))
		return 1
	}
	return chromiumBehave(cmp.Or(os.Getenv("STUB_BROWSER"), "ok"), 1)
}

// chromiumNode is node in its two roles. Run with `--input-type=module -e`
// it is the launch check: STUB_LAUNCH is always, never, hang, or libraries
// (the default), which launches once install-deps has succeeded. Run on
// node_modules/playwright/cli.js it is Playwright's CLI, and only
// `install-deps chromium` is expected: STUB_DEPS is a comma-separated plan,
// one entry per attempt (the last repeats), each ok, fail or hang, and an
// install-deps that succeeds creates STUB_STATE/libraries.
func chromiumNode(_ string, args []string) int {
	chromiumRecord("node", args)
	state := os.Getenv("STUB_STATE")
	libraries := filepath.Join(state, "libraries")
	if len(args) >= 2 && args[0] == "--input-type=module" && args[1] == "-e" {
		launch := cmp.Or(os.Getenv("STUB_LAUNCH"), "libraries")
		if launch == "hang" {
			time.Sleep(chromiumHang)
		}
		_, err := os.Stat(libraries) //nolint:gosec // G703: STUB_STATE is the scratch directory the test that started this stand-in created
		if launch == "always" || (launch == "libraries" && err == nil) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "browserType.launch: error while loading shared libraries: libglib-2.0.so.0")
		return 1
	}
	if !slices.Equal(args, chromiumInstallDeps) {
		fmt.Fprintln(os.Stderr, "unexpected node call: "+strings.Join(args, " "))
		return 1
	}
	counter := filepath.Join(state, "deps-attempts")
	attempt := 1
	if data, err := os.ReadFile(counter); err == nil { //nolint:gosec // G703: STUB_STATE is the scratch directory the test that started this stand-in created
		previous, _ := strconv.Atoi(string(data))
		attempt = previous + 1
	}
	if err := os.WriteFile(counter, []byte(strconv.Itoa(attempt)), 0o600); err != nil { //nolint:gosec // G703: below the test's scratch STUB_STATE
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	plan := strings.Split(cmp.Or(os.Getenv("STUB_DEPS"), "ok"), ",")
	if status := chromiumBehave(plan[min(attempt, len(plan))-1], 1); status != 0 {
		return status
	}
	if err := os.WriteFile(libraries, nil, 0o600); err != nil { //nolint:gosec // G703: below the test's scratch STUB_STATE
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// chromiumSudo records what it was asked to run, and runs it. The real one
// runs it as root and passes a signal on to that one process and to nothing
// it starts, and a timeout running as the user cannot signal root's
// processes, which is why the script hands sudo the timeout and not the
// other way round.
func chromiumSudo(_ string, args []string) int {
	chromiumRecord("sudo", args)
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	path, err := exec.LookPath(args[0])
	if err == nil {
		err = syscall.Exec(path, args, os.Environ()) //nolint:gosec // G702: the stand-in sudo runs what the script under test asked it to, which is what the test records and asserts
	}
	fmt.Fprintf(os.Stderr, "stand-in sudo: running %s: %v\n", args[0], err)
	return 1
}

// chromiumDpkg stands in for dpkg, which the script runs as
// `dpkg --configure -a` before a retry, to finish what a stopped attempt
// left half done. STUB_DPKG is ok, fail or hang.
func chromiumDpkg(_ string, args []string) int {
	chromiumRecord("dpkg", args)
	if !slices.Equal(args, []string{"--configure", "-a"}) {
		fmt.Fprintln(os.Stderr, "unexpected dpkg call: "+strings.Join(args, " "))
		return 1
	}
	return chromiumBehave(cmp.Or(os.Getenv("STUB_DPKG"), "ok"), 2)
}

// chromiumTripwire is apt or apt-get, which nothing but install-deps may
// reach.
func chromiumTripwire(name string, args []string) int {
	chromiumRecord(name, args)
	return 97
}

// chromiumID stands in for id, so that a case decides whether the script
// believes it is root. A GitHub-hosted runner is not; a container may be.
func chromiumID(_ string, args []string) int {
	if !slices.Equal(args, []string{"-u"}) {
		fmt.Fprintln(os.Stderr, "unexpected id call: "+strings.Join(args, " "))
		return 1
	}
	fmt.Println(cmp.Or(os.Getenv("STUB_UID"), "1001"))
	return 0
}

// chromiumTree is one scratch site directory with the stand-ins.
type chromiumTree struct {
	site, state, bin string
}

// newChromiumTree writes the stand-ins.
func newChromiumTree(t *testing.T) *chromiumTree {
	t.Helper()
	requireTool(t, "bash")
	requireTool(t, "timeout")
	scratch := t.TempDir()
	tree := &chromiumTree{site: filepath.Join(scratch, "site"), state: filepath.Join(scratch, "state"), bin: filepath.Join(scratch, "bin")}
	for _, dir := range []string{tree.site, tree.state} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
	}
	for name, role := range map[string]string{"pnpm": "chromium-pnpm", "node": "chromium-node", "sudo": "chromium-sudo", "id": "chromium-id", "dpkg": "chromium-dpkg"} {
		writeStandin(t, filepath.Join(tree.bin, name), role, "")
	}
	for _, name := range []string{"apt", "apt-get"} {
		writeStandin(t, filepath.Join(tree.bin, name), "chromium-tripwire", name)
	}
	return tree
}

// run runs the script from the stand-in site directory with env over the
// short bounds every case uses, and returns how it ended and the calls the
// stand-ins recorded.
func (c *chromiumTree) run(t *testing.T, env map[string]string) (result, []chromiumCall) {
	t.Helper()
	set := map[string]string{
		"PATH":       c.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"STUB_STATE": c.state,
		// Short enough that a case whose stand-in hangs ends in seconds.
		"PLAYWRIGHT_BROWSER_SECONDS":      "2",
		"PLAYWRIGHT_LAUNCH_SECONDS":       "2",
		"PLAYWRIGHT_DEPS_ATTEMPT_SECONDS": "2",
		"PLAYWRIGHT_DPKG_REPAIR_SECONDS":  "2",
	}
	maps.Copy(set, env)
	res := run(t, invocation{
		argv: []string{rootPath(t, "scripts", "ensure-playwright-chromium.sh")},
		env: environ(set, func(name string) bool {
			return strings.HasPrefix(name, "PLAYWRIGHT_") || strings.HasPrefix(name, "STUB_")
		}),
		dir: c.site,
	})
	var calls []chromiumCall
	for line := range strings.SplitSeq(strings.TrimSpace(readFile(t, filepath.Join(c.state, "calls.jsonl"))), "\n") {
		if line == "" {
			continue
		}
		var call chromiumCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("reading a recorded call: %v", err)
		}
		calls = append(calls, call)
	}
	return res, calls
}

// chromiumSequence names each call: browser, launch, sudo, deps, repair, or
// the tripwire that fired.
func chromiumSequence(calls []chromiumCall) []string {
	var names []string
	for _, call := range calls {
		switch {
		case call.Tool == "pnpm" && slices.Equal(call.Argv, chromiumInstallBrowser):
			names = append(names, "browser")
		case call.Tool == "node" && slices.Equal(call.Argv, chromiumInstallDeps):
			names = append(names, "deps")
		case call.Tool == "node" && len(call.Argv) >= 2 && call.Argv[0] == "--input-type=module" && call.Argv[1] == "-e":
			names = append(names, "launch")
		case call.Tool == "sudo":
			names = append(names, "sudo")
		case call.Tool == "dpkg" && slices.Equal(call.Argv, []string{"--configure", "-a"}):
			names = append(names, "repair")
		default:
			names = append(names, strings.Join(append([]string{call.Tool}, call.Argv...), " "))
		}
	}
	return names
}

// chromiumCount returns how many of the calls chromiumSequence names name.
func chromiumCount(calls []chromiumCall, name string) int {
	n := 0
	for _, s := range chromiumSequence(calls) {
		if s == name {
			n++
		}
	}
	return n
}

// chromiumCallsOf returns the calls of tool.
func chromiumCallsOf(calls []chromiumCall, tool string) []chromiumCall {
	return slices.DeleteFunc(slices.Clone(calls), func(c chromiumCall) bool { return c.Tool != tool })
}

// expectSequence fails the test unless calls are want.
func expectSequence(t *testing.T, calls []chromiumCall, want ...string) {
	t.Helper()
	if got := chromiumSequence(calls); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

// expectSaid fails the test unless output says every one of said.
func expectSaid(t *testing.T, output string, said ...string) {
	t.Helper()
	for _, s := range said {
		if !strings.Contains(output, s) {
			t.Errorf("the output does not say %q: %s", s, output)
		}
	}
}

// expectExit fails the test unless res ended with code.
func expectExit(t *testing.T, res result, code int) {
	t.Helper()
	if res.code != code {
		t.Errorf("exit %d, want %d: %s", res.code, code, res.output())
	}
}

// TestEnsureChromium_BrowserThatLaunches_IsLeftAloneAndAptIsNeverReached
// verifies the run of a cache hit.
func TestEnsureChromium_BrowserThatLaunches_IsLeftAloneAndAptIsNeverReached(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, map[string]string{"STUB_LAUNCH": "always"})
	expectExit(t, res, 0)
	expectSequence(t, calls, "browser", "launch")
	expectSaid(t, res.output(), "apt was not used")
	if strings.Contains(res.output(), "::warning") {
		t.Errorf("a warning was printed: %s", res.output())
	}
	for _, call := range calls {
		if call.Cwd != tree.site {
			t.Errorf("%s ran in %s, want the site directory", call.Tool, call.Cwd)
		}
	}
}

// TestEnsureChromium_InstallDeps_RunsAsRootInsideItsTimeout verifies how the
// script hands install-deps to sudo. Playwright hands sudo
// `sh -c "apt-get update&& ..."`, and sudo passes a signal on to that shell
// and to nothing it starts, while a timeout running as the runner's user
// cannot signal root's apt-get itself; so a timeout outside sudo left apt-get
// holding apt's lock against the next attempt. The timeout goes inside sudo,
// around Playwright's CLI, with node named by its path because sudo replaces
// PATH.
func TestEnsureChromium_InstallDeps_RunsAsRootInsideItsTimeout(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, nil)
	expectExit(t, res, 0)
	expectSequence(t, calls, "browser", "launch", "sudo", "deps", "launch")
	sudo := chromiumCallsOf(calls, "sudo")
	if len(sudo) == 0 {
		t.Fatal("sudo was never called")
	}
	want := append([]string{"--", "timeout", "--kill-after=15", "2", filepath.Join(tree.bin, "node")}, chromiumInstallDeps...)
	if !slices.Equal(sudo[0].Argv, want) {
		t.Errorf("sudo %q, want %q", sudo[0].Argv, want)
	}
	if sudo[0].Cwd != tree.site {
		t.Errorf("sudo ran in %s", sudo[0].Cwd)
	}
}

// TestEnsureChromium_InstallDepsAsRoot_NeedsNoSudo verifies the run as root.
func TestEnsureChromium_InstallDepsAsRoot_NeedsNoSudo(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, map[string]string{"STUB_UID": "0"})
	expectExit(t, res, 0)
	expectSequence(t, calls, "browser", "launch", "deps", "launch")
}

// TestEnsureChromium_LaunchCheck_LaunchesTheWayRehypeMermaidDoes verifies
// the launch check's program. mermaid-isomorphic, which rehype-mermaid
// renders through, calls chromium.launch() with no options on the playwright
// package the site depends on; the check is that call, from the site
// directory.
func TestEnsureChromium_LaunchCheck_LaunchesTheWayRehypeMermaidDoes(t *testing.T) {
	tree := newChromiumTree(t)
	_, calls := tree.run(t, map[string]string{"STUB_LAUNCH": "always"})
	node := chromiumCallsOf(calls, "node")
	if len(node) == 0 || len(node[0].Argv) < 3 || node[0].Argv[0] != "--input-type=module" || node[0].Argv[1] != "-e" {
		t.Fatalf("the launch check is %v", node)
	}
	expectSaid(t, node[0].Argv[2], `import { chromium } from "playwright";`, "await chromium.launch();", "await browser.newPage();", "process.exit(1);")
}

// TestEnsureChromium_BrowserThatDoesNotLaunch_GetsItsLibrariesAndIsLaunchedAgain
// verifies the run that needs apt once.
func TestEnsureChromium_BrowserThatDoesNotLaunch_GetsItsLibrariesAndIsLaunchedAgain(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, nil)
	expectExit(t, res, 0)
	expectSequence(t, calls, "browser", "launch", "sudo", "deps", "launch")
	expectSaid(t, res.output(), "::warning title=Playwright Chromium::Chromium does not launch", "libglib-2.0.so.0",
		"Chromium launches after its system libraries were installed.")
}

// TestEnsureChromium_FailedAttempt_IsRetriedAfterTheDpkgRepair verifies the
// retry. An attempt stopped while dpkg was unpacking leaves dpkg marked
// interrupted, and apt-get refuses to run until `dpkg --configure -a` has
// finished the job. A plain Ubuntu image on a slow link reached that state
// and failed its second attempt at once. The repair runs as root, inside a
// bound of its own, before every retry and never before the first attempt.
func TestEnsureChromium_FailedAttempt_IsRetriedAfterTheDpkgRepair(t *testing.T) {
	t.Run("an attempt that fails", func(t *testing.T) {
		tree := newChromiumTree(t)
		res, calls := tree.run(t, map[string]string{"STUB_DEPS": "fail,ok"})
		expectExit(t, res, 0)
		expectSequence(t, calls, "browser", "launch", "sudo", "deps", "sudo", "repair", "sudo", "deps", "launch")
		expectSaid(t, res.output(), "Attempt 1 exited with status 1.")
	})
	t.Run("an attempt that hangs", func(t *testing.T) {
		tree := newChromiumTree(t)
		res, calls := tree.run(t, map[string]string{"STUB_DEPS": "hang,ok", "PLAYWRIGHT_DPKG_REPAIR_SECONDS": "3"})
		expectExit(t, res, 0)
		expectSequence(t, calls, "browser", "launch", "sudo", "deps", "sudo", "repair", "sudo", "deps", "launch")
		sudo := chromiumCallsOf(calls, "sudo")
		if want := []string{"--", "timeout", "--kill-after=10", "3", "dpkg", "--configure", "-a"}; len(sudo) < 2 || !slices.Equal(sudo[1].Argv, want) {
			t.Errorf("the repair is %v, want sudo %q", sudo, want)
		}
		expectSaid(t, res.output(), "dpkg --configure -a, to finish what attempt 1 may have left half done")
	})
}

// TestEnsureChromium_RepairThatFailsOrHangs_DoesNotStopTheRetry verifies that
// a repair that fails is reported and the retry goes ahead: apt-get says what
// is wrong when the repair could not make it right.
func TestEnsureChromium_RepairThatFailsOrHangs_DoesNotStopTheRetry(t *testing.T) {
	said := regexp.MustCompile(`dpkg --configure -a exited with status (2|124)\.`)
	for _, behavior := range []string{"fail", "hang"} {
		t.Run(behavior, func(t *testing.T) {
			tree := newChromiumTree(t)
			res, calls := tree.run(t, map[string]string{"STUB_DEPS": "fail,ok", "STUB_DPKG": behavior, "PLAYWRIGHT_DPKG_REPAIR_SECONDS": "1"})
			expectExit(t, res, 0)
			if n := chromiumCount(calls, "deps"); n != 2 {
				t.Errorf("calls = %q, want two install-deps attempts", chromiumSequence(calls))
			}
			if !said.MatchString(res.output()) {
				t.Errorf("the output does not report the repair's status: %s", res.output())
			}
			if res.elapsed >= 30*time.Second {
				t.Errorf("the run took %s", res.elapsed)
			}
		})
	}
}

// TestEnsureChromium_AptThatHangs_FailsWithinTheBoundWithTheReason verifies
// the run whose apt never ends: two attempts of 2 s each and the launch
// checks, where the stand-in would sleep 120 s per attempt if nothing ended
// it.
func TestEnsureChromium_AptThatHangs_FailsWithinTheBoundWithTheReason(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, map[string]string{"STUB_DEPS": "hang"})
	expectExit(t, res, 1)
	expectSequence(t, calls, "browser", "launch", "sudo", "deps", "sudo", "repair", "sudo", "deps")
	expectSaid(t, res.output(), "Attempt 1 was stopped after 2 s.", "Attempt 2 was stopped after 2 s.",
		"::error title=Playwright Chromium::Chromium does not launch, and its system libraries could not be installed with apt (2 attempts of at most 2 s each).")
	if res.elapsed >= 30*time.Second {
		t.Errorf("the run took %s", res.elapsed)
	}
}

// TestEnsureChromium_Attempts_AreConfigurable verifies
// PLAYWRIGHT_DEPS_ATTEMPTS.
func TestEnsureChromium_Attempts_AreConfigurable(t *testing.T) {
	tree := newChromiumTree(t)
	res, calls := tree.run(t, map[string]string{"STUB_DEPS": "fail", "PLAYWRIGHT_DEPS_ATTEMPTS": "3"})
	expectExit(t, res, 1)
	if n := chromiumCount(calls, "deps"); n != 3 {
		t.Errorf("%d install-deps attempts, want 3", n)
	}
}

// TestEnsureChromium_LibrariesInstalledAndStillNoLaunch_IsNotRetried verifies
// that a browser that does not launch once apt succeeded is not sent to apt
// again: a second install-deps would install nothing the first did not. The
// error says apt succeeded, because the reader's next question is why the
// browser refuses to start, not why apt failed. A launch that runs out of
// time is said to have run out of time, not to have failed for want of a
// library.
func TestEnsureChromium_LibrariesInstalledAndStillNoLaunch_IsNotRetried(t *testing.T) {
	for _, tc := range []struct {
		name   string
		launch string
		said   []string
	}{
		{name: "a launch that fails", launch: "never", said: []string{
			"::warning title=Playwright Chromium::Chromium does not launch with the libraries this machine has",
			"::error title=Playwright Chromium::playwright install-deps chromium installed Chromium's system libraries, and Chromium still does not launch.",
		}},
		{name: "a launch that hangs", launch: "hang", said: []string{
			"::warning title=Playwright Chromium::Chromium did not launch within 2 s with the libraries this machine has",
			"::error title=Playwright Chromium::playwright install-deps chromium installed Chromium's system libraries, and Chromium still did not launch within 2 s. The launch check's output, if it printed any, is above.",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newChromiumTree(t)
			res, calls := tree.run(t, map[string]string{"STUB_LAUNCH": tc.launch})
			expectExit(t, res, 1)
			expectSequence(t, calls, "browser", "launch", "sudo", "deps", "launch")
			expectSaid(t, res.output(), tc.said...)
			if strings.Contains(res.output(), "could not be installed") {
				t.Error("the error blames apt, which succeeded")
			}
			if n := strings.Count(res.output(), "::error"); n != 1 {
				t.Errorf("%d errors were printed, want 1", n)
			}
			if res.elapsed >= 30*time.Second {
				t.Errorf("the run took %s", res.elapsed)
			}
		})
	}
}

// TestEnsureChromium_BrowserInstallThatFailsOrHangs_StopsBeforeTheLaunch
// verifies the failure of the browser download.
func TestEnsureChromium_BrowserInstallThatFailsOrHangs_StopsBeforeTheLaunch(t *testing.T) {
	for _, behavior := range []string{"fail", "hang"} {
		t.Run(behavior, func(t *testing.T) {
			tree := newChromiumTree(t)
			res, calls := tree.run(t, map[string]string{"STUB_BROWSER": behavior, "STUB_LAUNCH": "always"})
			expectExit(t, res, 1)
			expectSequence(t, calls, "browser")
			expectSaid(t, res.output(), "::error title=Playwright Chromium::playwright install chromium did not finish within 2 s")
			if res.elapsed >= 30*time.Second {
				t.Errorf("the run took %s", res.elapsed)
			}
		})
	}
}

// chromiumScriptDefault returns the default the script gives one of its
// bounds.
func chromiumScriptDefault(t *testing.T, script, name string) int {
	t.Helper()
	match := regexp.MustCompile(`\$\{` + name + `:-(\d+)\}`).FindStringSubmatch(script)
	if match == nil {
		t.Fatalf("%s has no default in the script", name)
	}
	value, _ := strconv.Atoi(match[1])
	return value
}

// chromiumKillAfter returns the --kill-after of the timeout the script bounds
// by a variable.
func chromiumKillAfter(t *testing.T, script, variable string) int {
	t.Helper()
	found := regexp.MustCompile(`timeout --kill-after=(\d+) "\$`+variable+`"`).FindAllStringSubmatch(script, -1)
	if len(found) != 1 {
		t.Fatalf("expected one timeout bounded by $%s, found %d", variable, len(found))
	}
	value, _ := strconv.Atoi(found[0][1])
	return value
}

// TestEnsureChromium_Workflows_RunTheScriptCappedAboveItsOwnBounds verifies
// the step caps. The step's timeout-minutes has to be above the longest the
// script can take with its CI defaults, every bound reached at once, so that
// a failure ends with the script's message rather than the runner's
// cancellation; and the job's above the step's.
func TestEnsureChromium_Workflows_RunTheScriptCappedAboveItsOwnBounds(t *testing.T) {
	script := readFile(t, rootPath(t, "scripts", "ensure-playwright-chromium.sh"))
	bound := func(name, variable string) int {
		return chromiumScriptDefault(t, script, name) + chromiumKillAfter(t, script, variable)
	}
	browser := bound("PLAYWRIGHT_BROWSER_SECONDS", "browser_seconds")
	launch := bound("PLAYWRIGHT_LAUNCH_SECONDS", "launch_seconds")
	attempt := bound("PLAYWRIGHT_DEPS_ATTEMPT_SECONDS", "attempt_seconds")
	repair := bound("PLAYWRIGHT_DPKG_REPAIR_SECONDS", "repair_seconds")
	attempts := chromiumScriptDefault(t, script, "PLAYWRIGHT_DEPS_ATTEMPTS")
	worst := browser + launch + attempts*attempt + (attempts-1)*repair + launch
	for _, tc := range []struct {
		workflow, job string
	}{
		{workflow: "ci.yml", job: "site-build"},
		{workflow: "pages.yml", job: "build"},
	} {
		t.Run(tc.workflow, func(t *testing.T) {
			text := readFile(t, rootPath(t, ".github", "workflows", tc.workflow))
			// The comments name the flag to say why it went; no command may
			// pass it.
			if regexp.MustCompile(`(?m)^[^#\n]*playwright install --with-deps`).MatchString(text) {
				t.Error("a command passes playwright install --with-deps")
			}
			block := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(tc.job) + `:\n((?:    .*\n|\n)+)`).FindStringSubmatch(text)
			if block == nil {
				t.Fatalf("job %s is missing", tc.job)
			}
			jobCap := regexp.MustCompile(`(?m)^    timeout-minutes: (\d+)$`).FindStringSubmatch(block[1])
			step := regexp.MustCompile(`(?m)^      - name: Install Playwright Chromium\n((?:        .*\n)+)`).FindStringSubmatch(block[1])
			if jobCap == nil {
				t.Fatalf("job %s has no timeout-minutes", tc.job)
			}
			if step == nil {
				t.Fatalf("the Chromium step is missing from %s", tc.job)
			}
			expectSaid(t, step[1], "run: ../scripts/ensure-playwright-chromium.sh\n", "working-directory: site\n")
			stepCap := regexp.MustCompile(`(?m)^        timeout-minutes: (\d+)$`).FindStringSubmatch(step[1])
			if stepCap == nil {
				t.Fatal("the Chromium step has no timeout-minutes")
			}
			stepMinutes, _ := strconv.Atoi(stepCap[1])
			jobMinutes, _ := strconv.Atoi(jobCap[1])
			if stepMinutes*60 <= worst {
				t.Errorf("the step is capped at %d min, and the script can take %d s", stepMinutes, worst)
			}
			if jobMinutes <= stepMinutes {
				t.Errorf("the job is capped at %d min, not above the step's %d", jobMinutes, stepMinutes)
			}
		})
	}
}

// TestEnsureChromium_Script_PassesShellcheck runs shellcheck on the script.
func TestEnsureChromium_Script_PassesShellcheck(t *testing.T) {
	shellcheck := requireTool(t, "shellcheck")
	res := run(t, invocation{argv: []string{shellcheck, rootPath(t, "scripts", "ensure-playwright-chromium.sh")}, env: os.Environ()})
	if res.code != 0 {
		t.Errorf("shellcheck: %s", res.output())
	}
}
