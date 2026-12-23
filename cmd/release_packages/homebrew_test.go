// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/standin"
)

// tapRun is one recorded run of update-homebrew-tap.sh.
type tapRun struct {
	Name           string   `json:"name"`
	Args           []string `json:"args"`
	FormulaVersion *string  `json:"formula_version"`
	Checksums      string   `json:"checksums"`
	Clone          bool     `json:"clone"`
	Exit           int      `json:"exit"`
	Stdout         string   `json:"stdout"`
	Stderr         string   `json:"stderr"`
	Formula        *string  `json:"formula"`
	PushedLog      string   `json:"pushed_log"`
	LocalLog       string   `json:"local_log"`
}

// tapGit runs git for the replay with the record's environment, failing the
// test on an error, and returns its stdout.
func tapGit(t *testing.T, env []string, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := outputOf(cmd)
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// layOutTap builds what one recorded tap run started from: LICENSE, a bare
// tap with the recorder's first commit and, unless the run clones it, a
// clone holding the formula of the version it names, rendered by this
// command as the recorder rendered it with the script.
func layOutTap(t *testing.T, record stampRecord, run tapRun, env []string) string {
	t.Helper()
	tree := t.TempDir()
	writeTree(t, tree, map[string][]byte{"LICENSE": []byte(record.License), "dist/checksums.txt": []byte(run.Checksums)})
	bare := filepath.Join(tree, "tap.git")
	tapGit(t, env, tree, "init", "-q", "--bare", "-b", "main", bare)
	seed := filepath.Join(tree, "seed")
	tapGit(t, env, tree, "clone", "-q", bare, seed)
	writeTree(t, seed, map[string][]byte{"README.md": []byte("tap\n")})
	tapGit(t, env, seed, "add", "README.md")
	tapGit(t, env, seed, "-c", "user.name=Tap", "-c", "user.email=tap@example.com", "commit", "-q", "-m", "init")
	tapGit(t, env, seed, "push", "-q", "origin", "HEAD:main")
	if err := os.RemoveAll(seed); err != nil {
		t.Fatal(err)
	}
	if run.Clone {
		return tree
	}
	tapGit(t, env, tree, "clone", "-q", bare, "tap")
	if run.FormulaVersion != nil {
		seedSums := filepath.Join("dist", "seed.txt")
		writeTree(t, tree, map[string][]byte{seedSums: []byte(record.Stamps[0].Files["dist/checksums.txt"])})
		var out bytes.Buffer
		if code := runHomebrew(tree, []string{seedSums, *run.FormulaVersion, "tap"}, &out, &out, env); code != 0 {
			t.Fatalf("seeding the tap with %s exited %d: %s", *run.FormulaVersion, code, out.String())
		}
		if err := os.Remove(filepath.Join(tree, seedSums)); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

// TestHomebrew_RecordedRuns_MatchTheScript replays every recorded tap run
// against a local bare tap, with the record's git environment, and holds the
// exit code, stdout, stderr, the formula and both logs to the script's. The
// release checks the formula with ruby -c, so on CI, where GitHub sets CI on
// every step, a missing git or ruby fails the test rather than skipping
// every recorded run, as the script's suite did.
func TestHomebrew_RecordedRuns_MatchTheScript(t *testing.T) {
	var missing error
	for _, tool := range []string{"git", "ruby"} {
		if _, err := exec.LookPath(tool); err != nil && missing == nil {
			missing = err
		}
	}
	if missing != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("the tap update needs git and ruby, and CI must run these cases rather than skip them: %v", missing)
		}
		t.Skipf("the tap update needs git and ruby: %v", missing)
	}
	record := readStampRecord(t)
	for _, run := range record.Taps {
		t.Run(run.Name, func(t *testing.T) {
			env := os.Environ()
			for key, value := range record.GitEnv {
				env = append(env, key+"="+value)
			}
			tree := layOutTap(t, record, run, env)
			env = append(env, "TAP_REPO="+filepath.Join(tree, "tap.git"))
			var stdout, stderr bytes.Buffer
			code := runHomebrew(tree, run.Args, &stdout, &stderr, env)
			// git prints the tap's path with the host's separator, a
			// backslash on Windows, where the script ran on a slash.
			placeholder := strings.NewReplacer(tree+string(filepath.Separator), "<tree>/", tree, "<tree>")
			if code != run.Exit {
				t.Errorf("exit %d, the script exited %d (stderr %q)", code, run.Exit, stderr.String())
			}
			if got := placeholder.Replace(stdout.String()); got != run.Stdout {
				t.Errorf("stdout differs from the script's:\n--- got\n%s\n--- want\n%s", got, run.Stdout)
			}
			if got := placeholder.Replace(stderr.String()); got != run.Stderr {
				t.Errorf("stderr differs from the script's:\n--- got\n%s\n--- want\n%s", got, run.Stderr)
			}
			compareTap(t, run, tree, env)
		})
	}
}

// compareTap holds the formula a run left and the logs of the tap and of
// its clone to what the script left.
func compareTap(t *testing.T, run tapRun, tree string, env []string) {
	t.Helper()
	clone := filepath.Join(tree, run.Args[2])
	formula, err := os.ReadFile(filepath.Join(clone, "Formula", "gitlab-mcp-server.rb"))
	switch {
	case run.Formula == nil && err == nil:
		t.Errorf("a formula was written where the script wrote none")
	case run.Formula != nil && string(formula) != *run.Formula:
		t.Errorf("the formula differs from the script's (%v):\n--- got\n%s\n--- want\n%s", err, formula, *run.Formula)
	}
	if got := tapGit(t, env, tree, "--git-dir", filepath.Join(tree, "tap.git"), "log", "--format=%H %an <%ae> %s", "main"); got != run.PushedLog {
		t.Errorf("the tap holds:\n%s\nthe script left:\n%s", got, run.PushedLog)
	}
	if _, statErr := os.Stat(clone); statErr == nil {
		if got := tapGit(t, env, clone, "log", "--format=%H %an <%ae> %s", "HEAD"); got != run.LocalLog {
			t.Errorf("the clone holds:\n%s\nthe script left:\n%s", got, run.LocalLog)
		}
	}
}

// sortVOrder is versions in the order GNU sort -V gives them: the ones a
// release names, prereleases and leading zeros included, and what decides
// where a suffix is cut.
func sortVOrder() []string {
	return []string{"1.0", "1.00", "1.0.a", "1.0.", "1.0.0", "1.2", "1.2.0", "1.2.0-1", "1.2.0-rc.1", "1.2.0-rc.2", "1.2.0-rc.10", "1.2.1", "1.10.0", "1.010.1", "2.0.0~beta", "2.0.0", "2.0.0.~1~", "2.0.0.a9", "2.0.0.a10", "2.0.0.t~", "2.0.0.t2", "2.0.0.tar", "9", "10", "10.0.0", "25"}
}

// TestSortVersionCompare_OrdersAsSortV holds the downgrade check's order to
// GNU sort -V's, as sortVOrder states it, on every platform.
func TestSortVersionCompare_OrdersAsSortV(t *testing.T) {
	ordered := sortVOrder()
	for i := range len(ordered) - 1 {
		a, b := ordered[i], ordered[i+1]
		t.Run(a+" before "+b, func(t *testing.T) {
			if sortVersionCompare(a, b) >= 0 || sortVersionCompare(b, a) <= 0 {
				t.Errorf("%s does not sort before %s", a, b)
			}
		})
	}
	if sortVersionCompare("", "1") >= 0 || sortVersionCompare("1", "") <= 0 || sortVersionCompare("1", "1") != 0 {
		t.Error("an empty version does not sort first")
	}
}

// TestSortVOrder_IsTheOrderOfGNUSort holds the table to the program it
// speaks for, where the host has it. Only GNU coreutils from 9.1 on is asked:
// the sort of macOS and the older GNU one Git for Windows carries cut the
// suffix of a version elsewhere, 1.0. and 1.00 among them, and neither is the
// order the downgrade check follows.
func TestSortVOrder_IsTheOrderOfGNUSort(t *testing.T) {
	sortV, err := exec.LookPath("sort")
	if err != nil {
		t.Skipf("no sort to ask: %v", err)
	}
	banner, err := outputOf(exec.CommandContext(t.Context(), sortV, "--version"))
	var major, minor int
	if _, scanErr := fmt.Sscanf(string(banner), "sort (GNU coreutils) %d.%d", &major, &minor); err != nil || scanErr != nil || major < 9 || major == 9 && minor < 1 {
		t.Skipf("%s is not the sort of GNU coreutils 9.1 or later: %q (%v)", sortV, banner, errors.Join(err, scanErr))
	}

	ordered := sortVOrder()
	shuffled := slices.Clone(ordered)
	slices.Reverse(shuffled)
	cmd := exec.CommandContext(t.Context(), sortV, "-V")
	cmd.Stdin = strings.NewReader(strings.Join(shuffled, "\n") + "\n")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := outputOf(cmd)
	if err != nil {
		t.Fatalf("sort -V: %v", err)
	}
	if got := strings.Fields(string(out)); !slices.Equal(got, ordered) {
		t.Errorf("sort -V orders them %q, the table %q", got, ordered)
	}
}

// TestFilePrefixLen_ASuffix_IsCutAtTheEndAlone holds the cut to gnulib's: any
// number of parts at the end that open with a letter or a tilde, none that
// opens with a digit, none that holds anything else, and no lone dot.
func TestFilePrefixLen_ASuffix_IsCutAtTheEndAlone(t *testing.T) {
	t.Parallel()

	for version, want := range map[string]string{
		"": "", "1.0.0": "1.0.0", "1.0.": "1.0.",
		"1.0.a": "1.0", "1.0.z": "1.0", "1.0.A": "1.0", "1.0.Z": "1.0", "1.0.~1~": "1.0",
		"1.0.tar.gz": "1.0", "1.0.t09z~": "1.0", "a.b": "a",
		"1.0.a.9": "1.0.a.9", "1.0.a-b": "1.0.a-b", "1.0.[": "1.0.[", "1.0.{": "1.0.{", "1.0.@": "1.0.@",
	} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()

			if got := version[:filePrefixLen(version)]; got != want {
				t.Errorf("the prefix of %q is %q, want %q", version, got, want)
			}
		})
	}
}

// TestTapUpdate_Lookup_ReadsTheLastValueSet verifies that a variable is read
// as the shell read it: the last of two values, an empty one included, and
// an entry that sets nothing passed over.
func TestTapUpdate_Lookup_ReadsTheLastValueSet(t *testing.T) {
	t.Parallel()

	u := &tapUpdate{env: []string{"TAP_REPO", "TAP_REPO=first", "OTHER=x", "TAP_REPO=second=2", "EMPTY=was", "EMPTY="}}
	for name, want := range map[string]string{"TAP_REPO": "second=2", "EMPTY": "", "ABSENT": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := u.lookup(name); got != want {
				t.Errorf("lookup(%s) = %q, want %q", name, got, want)
			}
		})
	}
}

// TestHomebrew_RefusesWhatItCannotUse holds the refusals that end a run
// before the tap is touched: a usage error, a checksums.txt it cannot read
// and a tree without LICENSE.
func TestHomebrew_RefusesWhatItCannotUse(t *testing.T) {
	record := readStampRecord(t)
	tree := t.TempDir()
	writeTree(t, tree, map[string][]byte{"dist/checksums.txt": []byte(record.Stamps[0].Files["dist/checksums.txt"])})
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"too few arguments", []string{"dist/checksums.txt"}, 2, "homebrew takes"},
		{"too many arguments", []string{"dist/checksums.txt", "1.0.0", "tap", "extra"}, 2, "homebrew takes"},
		{"no checksums.txt", []string{"dist/none.txt", "1.0.0"}, 1, "none.txt"},
		{"no LICENSE", []string{"dist/checksums.txt", "1.0.0"}, 1, "no LICENSE at"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runIn(tree, append([]string{"homebrew"}, tc.args...), &stdout, &stderr, os.Getenv); code != tc.code || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("exit %d, stderr %q; want %d naming %q", code, stderr.String(), tc.code, tc.want)
			}
		})
	}
}

// The variables that make this test binary, written as git or ruby, stand in
// for the tool: the file each call is logged to, one line of name and
// arguments, and a call with the exit status it ends with, as
// `git push=7`, which decides every call that starts with it.
const (
	fakeTapCallsEnv  = "RELEASE_PACKAGES_FAKE_TAP_CALLS"
	fakeTapStatusEnv = "RELEASE_PACKAGES_FAKE_TAP_STATUS"
)

// fakeTapTool is the git or ruby fakeTapCallsEnv selects. A clone makes the
// directory it names a repository, as far as the subcommand looks, and
// `git diff --cached --quiet` exits 1, for a formula that changed; every
// other call succeeds, `ruby -c` saying so on stdout as ruby does.
func fakeTapTool(calls, name string, args []string, stdout, stderr io.Writer) int {
	call := strings.Join(append([]string{name}, args...), " ")
	log, err := os.OpenFile(calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //#nosec G304,G703 -- the log the test named
	if err == nil {
		_, err = fmt.Fprintln(log, call)
		err = errors.Join(err, log.Close())
	}
	if err != nil {
		fmt.Fprintf(stderr, "stand-in %s: logging the call: %v\n", name, err)
		return 125
	}
	if prefix, status, set := strings.Cut(os.Getenv(fakeTapStatusEnv), "="); set && strings.HasPrefix(call, prefix) {
		code, atoiErr := strconv.Atoi(status)
		if atoiErr != nil {
			return 125
		}
		return code
	}
	switch args[0] {
	case "clone":
		if err = os.MkdirAll(filepath.Join(args[len(args)-1], ".git"), 0o750); err != nil { //#nosec G703 -- the clone the test asked for, in its scratch tree
			return 125
		}
	case "diff":
		return 1
	case "-c":
		fmt.Fprintln(stdout, "Syntax OK")
	}
	return 0
}

// tapTree lays out what a tap update reads: LICENSE and a checksums.txt that
// names every asset the formula does.
func tapTree(t *testing.T) string {
	t.Helper()
	record := readStampRecord(t)
	tree := t.TempDir()
	writeTree(t, tree, map[string][]byte{
		"LICENSE":            []byte(record.License),
		"dist/checksums.txt": []byte(record.Stamps[0].Files["dist/checksums.txt"]),
	})
	return tree
}

// standInTapTools puts the stand-in git and ruby on PATH, and nothing else.
func standInTapTools(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"git", "ruby"} {
		writeStandIn(t, bin, tool, standin.Spec{})
	}
	t.Setenv("PATH", bin)
}

// tapOutcome is how a tap update over the stand-ins ended, with the calls it
// made of them in order.
type tapOutcome struct {
	code           int
	stdout, stderr string
	calls          []string
}

// updateTap runs the subcommand over tree with the stand-ins of
// standInTapTools, status naming a call and the exit status it ends with.
func updateTap(t *testing.T, tree, status string, args ...string) tapOutcome {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	env := append(os.Environ(), fakeTapCallsEnv+"="+calls, fakeTapStatusEnv+"="+status)
	var stdout, stderr bytes.Buffer
	code := runHomebrew(tree, append([]string{"dist/checksums.txt", "9.8.7", "tap"}, args...), &stdout, &stderr, env)
	outcome := tapOutcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
	data, err := os.ReadFile(calls)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	outcome.calls = strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
	return outcome
}

// The calls of a tap update, in order: what checks and stages the formula,
// and what a run then does with a formula that changed.
var (
	tapStagingCalls = []string{
		"git clone --depth 1 " + defaultTapRepo + " tap",
		"ruby -c " + tapFormula,
		"git config user.name " + tapAuthorName,
		"git config user.email " + tapAuthorEmail,
		"git add " + tapFormula,
		"git diff --cached --quiet",
	}
	tapCommitCall = "git commit -m gitlab-mcp-server 9.8.7"
	tapPushCall   = "git push origin HEAD:main"
	tapShowCalls  = []string{
		"git --no-pager show --stat --format=%h %s HEAD",
		"git --no-pager diff HEAD~1 -- " + tapFormula,
	}
)

// TestHomebrew_EachWayARunEnds_MakesTheseCalls holds the whole sequence of
// git and ruby calls to what the release publishes: the project's own tap is
// cloned when TAP_REPO names none, a changed formula is committed and pushed,
// a dry run shows the commit and pushes nothing, and a formula that did not
// change is not committed. The stand-ins make it run where there is no ruby.
// It replaces PATH, so it does not run in parallel.
func TestHomebrew_EachWayARunEnds_MakesTheseCalls(t *testing.T) {
	standInTapTools(t)
	t.Setenv("TAP_REPO", "")
	for _, tc := range []struct {
		name, status string
		args         []string
		calls        []string
		said         string
	}{
		{name: "a changed formula", calls: slices.Concat(tapStagingCalls, []string{tapCommitCall, tapPushCall}), said: "Tap formula updated to v9.8.7\n"},
		{name: "a dry run", args: []string{"--dry-run"}, calls: slices.Concat(tapStagingCalls, []string{tapCommitCall}, tapShowCalls), said: "Dry run: the tap would receive this commit, nothing was pushed\n"},
		{name: "a formula already there", status: "git diff --cached=0", calls: tapStagingCalls, said: "Tap formula already up to date for v9.8.7\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := tapTree(t)
			got := updateTap(t, tree, tc.status, tc.args...)
			if got.code != 0 || got.stdout != tc.said || got.stderr != "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q and nothing", got.code, got.stdout, got.stderr, tc.said)
			}
			if !slices.Equal(got.calls, tc.calls) {
				t.Errorf("the run called\n%s\nwant\n%s", strings.Join(got.calls, "\n"), strings.Join(tc.calls, "\n"))
			}
			formula, err := os.ReadFile(filepath.Join(tree, "tap", filepath.FromSlash(tapFormula)))
			if err != nil || !strings.Contains(string(formula), `version "9.8.7"`) || strings.Contains(string(formula), "${") {
				t.Errorf("the formula is not the release's (%v):\n%s", err, formula)
			}
		})
	}
}

// TestHomebrew_TheClone_ComesFromTheTapNamedAndOnlyWhenThereIsNone verifies
// where the tap comes from: TAP_REPO when it is set, over a .git that is a
// file, which is no clone of the tap, and nowhere when the clone is there.
// It replaces PATH, so it does not run in parallel.
func TestHomebrew_TheClone_ComesFromTheTapNamedAndOnlyWhenThereIsNone(t *testing.T) {
	standInTapTools(t)
	t.Setenv("TAP_REPO", "https://tap.test/fork.git")
	for _, tc := range []struct{ name, has, first string }{
		{name: "no clone", first: "git clone --depth 1 https://tap.test/fork.git tap"},
		{name: "a clone", has: "tap/.git/HEAD", first: "ruby -c " + tapFormula},
		{name: "a .git that is a file", has: "tap/.git", first: "git clone --depth 1 https://tap.test/fork.git tap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := tapTree(t)
			if tc.has != "" {
				writeFile(t, tree, tc.has, []byte("ref: refs/heads/main\n"))
			}
			// The first call ends the run, which is all this reads.
			got := updateTap(t, tree, tc.first+"=7")
			if got.code != 7 || !slices.Equal(got.calls, []string{tc.first}) {
				t.Errorf("exit %d after %q, want 7 after %q", got.code, got.calls, tc.first)
			}
		})
	}
}

// TestHomebrew_ACallThatFails_EndsTheRunWithItsStatus verifies that the first
// git or ruby call to fail ends the run with that call's exit status, makes
// no call after it and claims no update: a formula ruby refuses is never
// committed, and a commit that fails is never pushed.
func TestHomebrew_ACallThatFails_EndsTheRunWithItsStatus(t *testing.T) {
	standInTapTools(t)
	t.Setenv("TAP_REPO", "")
	for _, tc := range []struct {
		call string
		args []string
	}{
		{call: "git clone"},
		{call: "ruby -c"},
		{call: "git config user.email"},
		{call: "git add"},
		{call: "git commit"},
		{call: "git push"},
		{call: "git --no-pager show", args: []string{"--dry-run"}},
		{call: "git --no-pager diff", args: []string{"--dry-run"}},
	} {
		t.Run(tc.call, func(t *testing.T) {
			got := updateTap(t, tapTree(t), tc.call+"=7", tc.args...)
			if got.code != 7 {
				t.Errorf("exit %d, want the call's 7 (stderr %q)", got.code, got.stderr)
			}
			if last := got.calls[len(got.calls)-1]; !strings.HasPrefix(last, tc.call) {
				t.Errorf("the run went on to %q after %q failed", last, tc.call)
			}
			if strings.Contains(got.stdout, "Tap formula") {
				t.Errorf("a failed run printed %q", got.stdout)
			}
		})
	}
}

// TestHomebrew_AnAssetChecksumsDoNotName_RefusesTheRun verifies that the
// formula is never rendered with an asset's hash missing, whichever asset it
// is, and that the refusal names it.
func TestHomebrew_AnAssetChecksumsDoNotName_RefusesTheRun(t *testing.T) {
	t.Parallel()

	for _, asset := range []string{
		"gitlab-mcp-server-darwin-arm64", "gitlab-mcp-server-darwin-amd64", "gitlab-mcp-server-linux-arm64", "gitlab-mcp-server-linux-amd64", noticesName,
	} {
		t.Run(asset, func(t *testing.T) {
			t.Parallel()

			tree := tapTree(t)
			file := filepath.Join(tree, "dist", checksumsName)
			sums, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			kept := slices.DeleteFunc(strings.SplitAfter(string(sums), "\n"), func(line string) bool { return strings.HasSuffix(line, "  "+asset+"\n") })
			writeFile(t, tree, "dist/"+checksumsName, []byte(strings.Join(kept, "")))
			var stdout, stderr bytes.Buffer
			code := runHomebrew(tree, []string{"dist/checksums.txt", "9.8.7", "tap"}, &stdout, &stderr, nil)
			if want := "ERROR: no checksum for " + asset + " in dist/checksums.txt\n"; code != 1 || stderr.String() != want {
				t.Errorf("exit %d, stderr %q; want 1 and %q", code, stderr.String(), want)
			}
			if _, statErr := os.Stat(filepath.Join(tree, "tap")); !os.IsNotExist(statErr) {
				t.Errorf("the run touched the tap's clone: %v", statErr)
			}
		})
	}
}

// TestHomebrew_AFormulaItCannotWrite_EndsBeforeGitRuns covers a clone whose
// Formula is a file and one whose formula is a directory: each ends the run
// with the reason and no commit is attempted, which a run given no
// environment to find git in would report.
func TestHomebrew_AFormulaItCannotWrite_EndsBeforeGitRuns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, blocker string }{
		{name: "the directory is a file", blocker: "tap/Formula"},
		{name: "the formula is a directory", blocker: "tap/" + tapFormula + "/kept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tree := tapTree(t)
			writeFile(t, tree, "tap/.git/HEAD", []byte("ref: refs/heads/main\n"))
			writeFile(t, tree, tc.blocker, []byte("kept"))
			var stdout, stderr bytes.Buffer
			code := runHomebrew(tree, []string{"dist/checksums.txt", "9.8.7", "tap"}, &stdout, &stderr, nil)
			if code != 1 || !strings.HasPrefix(stderr.String(), "ERROR: ") || !strings.Contains(stderr.String(), "Formula") || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("exit %d, stderr %q; want 1 and one ERROR line naming the path", code, stderr.String())
			}
			if data, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(tc.blocker))); err != nil || string(data) != "kept" {
				t.Errorf("what was in the way is now %q (%v)", data, err)
			}
		})
	}
}

// TestTapUpdate_RefuseADowngrade_ReadsTheVersionTheTapHolds covers what the
// check lets through and what it refuses: no formula, one with no version
// line, an older release and the same one are rewritten, and a newer one is
// not.
func TestTapUpdate_RefuseADowngrade_ReadsTheVersionTheTapHolds(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, held string
		code       int
	}{
		{name: "no formula"},
		{name: "a formula with no version", held: "class GitlabMcpServer < Formula\nend\n"},
		{name: "a formula with an empty version", held: "  version \"\"\n"},
		{name: "an older release", held: "  version \"9.8.6\"\n"},
		{name: "the same release", held: "  version \"9.8.7\"\n"},
		{name: "a newer release", held: "  version \"9.10.0\"\n", code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			if tc.held != "" {
				writeFile(t, dir, "formula.rb", []byte(tc.held))
			}
			var stderr bytes.Buffer
			u := &tapUpdate{version: "9.8.7", stderr: &stderr}
			if code := u.refuseADowngrade(filepath.Join(dir, "formula.rb")); code != tc.code {
				t.Errorf("refuseADowngrade = %d, want %d (stderr %q)", code, tc.code, stderr.String())
			}
			want := ""
			if tc.code != 0 {
				want = "ERROR: the tap already holds 9.10.0, newer than 9.8.7; a formula never moves back to an older release\n"
			}
			if stderr.String() != want {
				t.Errorf("stderr %q, want %q", stderr.String(), want)
			}
		})
	}
}

// TestHomebrew_ATapHoldingANewerRelease_KeepsItsFormula verifies that a
// release older than the formula in the clone ends the run before the formula
// is rewritten.
func TestHomebrew_ATapHoldingANewerRelease_KeepsItsFormula(t *testing.T) {
	t.Parallel()

	const held = "  version \"9.10.0\"\n"
	tree := tapTree(t)
	writeFile(t, tree, "tap/.git/HEAD", []byte("ref: refs/heads/main\n"))
	writeFile(t, tree, "tap/"+tapFormula, []byte(held))
	var stdout, stderr bytes.Buffer
	code := runHomebrew(tree, []string{"dist/checksums.txt", "9.8.7", "tap"}, &stdout, &stderr, nil)
	if code != 1 || !strings.HasPrefix(stderr.String(), "ERROR: the tap already holds 9.10.0") {
		t.Errorf("exit %d, stderr %q; want 1 and the newer release named", code, stderr.String())
	}
	if data, err := os.ReadFile(filepath.Join(tree, "tap", filepath.FromSlash(tapFormula))); err != nil || string(data) != held {
		t.Errorf("the formula is now %q (%v), want it as it was", data, err)
	}
}

// leaveNoWorkingDirectory moves the test into a directory and removes it, so
// that no relative path can be made absolute. Only Linux can be made to fail
// that way: Windows refuses to remove a process's working directory and macOS
// keeps answering getcwd from the path it remembers, so the test is skipped
// there. It changes the working directory, so its test cannot run in
// parallel.
func leaveNoWorkingDirectory(t *testing.T) {
	t.Helper()
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skipf("this platform will not remove the working directory: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this platform's getcwd still answers after the working directory is removed")
	}
}

// TestHomebrew_NoWorkingDirectory_IsReported covers a run from a directory
// that is gone, whose LICENSE cannot be named by an absolute path.
func TestHomebrew_NoWorkingDirectory_IsReported(t *testing.T) {
	sums := filepath.Join(tapTree(t), "dist", checksumsName)
	leaveNoWorkingDirectory(t)
	var stdout, stderr bytes.Buffer
	code := runHomebrew(".", []string{sums, "9.8.7", "tap"}, &stdout, &stderr, nil)
	if code != 1 || !strings.HasPrefix(stderr.String(), "ERROR: getwd: ") {
		t.Errorf("exit %d, stderr %q; want 1 and the working directory named as the reason", code, stderr.String())
	}
}

// treePlaceholder stands, in a declared stderr, for the scratch tree a run
// reads from.
const treePlaceholder = "<tree>"

// homebrewChecksumDifferences are the checksums files the script's awk and
// cmd/internal/releaseassets read differently, each a rewrite of the
// record's checksums.txt as GoReleaser writes it, with the stderr the run
// ends on. The tree holds no LICENSE, so a file that is read ends the run on
// the LICENSE refusal, after the hashes and before the tap is touched.
var homebrewChecksumDifferences = []struct {
	name    string
	rewrite func(string) string
	stderr  string
}{
	{
		// The stamp's recorded file of that name: the awk skipped the lines
		// it could not split and rendered the formula.
		name:    "a checksums file with blank and odd lines",
		rewrite: func(sums string) string { return "\n" + sums + "lonely\n\n" },
		stderr:  checksumsRefusal(1, ""),
	},
	{
		// The awk printed both hashes and the formula carried them on two
		// lines of one sha256 stanza.
		name:    "a name listed twice",
		rewrite: func(sums string) string { return sums + strings.Repeat("0", 64) + "  gitlab-mcp-server-linux-amd64\n" },
		stderr:  "ERROR: " + checksumsPlaceholder + ":8: gitlab-mcp-server-linux-amd64 is listed twice\n",
	},
	{
		// The awk split on any blank, so a tab or one space read as two
		// spaces did; GoReleaser writes two spaces and nothing else.
		name:    "a tab between digest and name",
		rewrite: func(sums string) string { return strings.ReplaceAll(sums, "  ", "\t") },
		stderr:  checksumsRefusal(1, recordedNoticesDigest+"\t"+noticesName),
	},
	{
		name:    "one space between digest and name",
		rewrite: func(sums string) string { return strings.ReplaceAll(sums, "  ", " ") },
		stderr:  checksumsRefusal(1, recordedNoticesDigest+" "+noticesName),
	},
	{
		// Not a difference: the awk read a last line with no newline, and
		// so does the parser, so the run gets past the hashes.
		name:    "a last line with no newline",
		rewrite: func(sums string) string { return strings.TrimSuffix(sums, "\n") },
		stderr:  "ERROR: no LICENSE at " + filepath.Join(treePlaceholder, "LICENSE") + " to hash\n",
	},
}

// TestHomebrew_ChecksumsTheScriptReadOtherwise_FollowTheSharedParser runs
// the tap update over each of homebrewChecksumDifferences and holds the
// stderr it ends on, with nothing on stdout and no tap cloned: every one of
// them ends before git runs.
func TestHomebrew_ChecksumsTheScriptReadOtherwise_FollowTheSharedParser(t *testing.T) {
	t.Parallel()

	record := readStampRecord(t)
	sums := record.Stamps[0].Files["dist/checksums.txt"]
	for _, tc := range homebrewChecksumDifferences {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tree := t.TempDir()
			writeTree(t, tree, map[string][]byte{"dist/checksums.txt": []byte(tc.rewrite(sums))})
			var stdout, stderr bytes.Buffer
			code := runHomebrew(tree, []string{"dist/checksums.txt", "9.8.7", "tap"}, &stdout, &stderr, nil)
			want := strings.NewReplacer(checksumsPlaceholder, localPath(tree, "dist/checksums.txt"), treePlaceholder, tree).Replace(tc.stderr)
			if code != 1 || stdout.Len() != 0 || stderr.String() != want {
				t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing and %q", code, stdout.String(), stderr.String(), want)
			}
			if _, err := os.Stat(filepath.Join(tree, "tap")); !os.IsNotExist(err) {
				t.Errorf("the run touched the tap's clone: %v", err)
			}
		})
	}
}

// TestTapUpdate_Command_ReportsTheExitCode covers the runner the tap update
// drives git and ruby with, apart from the recorded runs that need both: the
// program runs in dir with the run's environment, its output goes where the
// subcommand's goes unless quiet, its exit code is returned, and a program
// that cannot be started is 127 with the reason on stderr.
func TestTapUpdate_Command_ReportsTheExitCode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	program := writeStandIn(t, t.TempDir(), "program", standin.Spec{Env: map[string]string{fakeProgramEnv: "TAP_VALUE"}})
	for _, tc := range []struct {
		name       string
		program    string
		exit       string
		quiet      bool
		code       int
		stdout     string
		stderrPart string
	}{
		{name: "succeeds", program: program, exit: "0", code: 0, stdout: "out " + filepath.Base(dir) + " set\n", stderrPart: "err\n"},
		{name: "fails quietly", program: program, exit: "4", quiet: true, code: 4, stderrPart: "err\n"},
		{name: "cannot start", program: filepath.Join(dir, "no-such-program"), exit: "0", code: 127, stderrPart: "no-such-program: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			u := &tapUpdate{env: []string{"TAP_VALUE=set"}, stdout: &stdout, stderr: &stderr}
			if code := u.command(dir, tc.quiet, tc.program, tc.exit); code != tc.code {
				t.Errorf("command exit = %d, want %d", code, tc.code)
			}
			if stdout.String() != tc.stdout || !strings.Contains(stderr.String(), tc.stderrPart) {
				t.Errorf("stdout %q, stderr %q; want stdout %q and stderr naming %q", stdout.String(), stderr.String(), tc.stdout, tc.stderrPart)
			}
		})
	}
}
