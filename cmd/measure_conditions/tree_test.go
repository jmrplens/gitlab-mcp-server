// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	runs "github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/recipe"
)

// treeListing is a listing of the three packages the tree tests measure.
func treeListing() string {
	const module = "example.com/m"
	return row(module+"/cmd/a", module, "a.go", "", "", "") +
		row(module+"/internal/b", module, "b.go", "", "", "") +
		row(module+"/internal/c", module, "c.go", "", "", "")
}

// treeRecipe answers for the three packages: one measured, one whose gate
// held its one condition, and one the recipe could not measure.
func treeRecipe() *fakeRecipe {
	return &fakeRecipe{
		outputs: map[string]string{
			"./cmd/a":      "Condition coverage: 9/10\n",
			"./internal/b": "Condition coverage: 3/4\n" + `b.go:7:2: condition "y" was never evaluated` + "\n" + "gobco: held:\n" + `  b.go:7:2: condition "y" was never evaluated` + "\n",
			"./internal/c": "gobco: gobco exited 1 on ./internal/c\n",
		},
		status: map[string]int{"./cmd/a": 0, "./internal/b": 3, "./internal/c": 1},
	}
}

// TestRunTree_Usage_IsRefusedWithStatus2 verifies every way the command line
// can be wrong, before anything is listed: an unknown flag, an argument, no
// records, no commit outside a repository, a -parallel below one, and a gate
// or a mode the recipe would refuse.
func TestRunTree_Usage_IsRefusedWithStatus2(t *testing.T) {
	t.Parallel()
	const flagsWanted = "measure_conditions: tree takes a non-empty -records, a -parallel of at least 1, and no arguments\n"
	cases := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{name: "an unknown flag", args: []string{"-record", "r"}, wantStderr: "flag provided but not defined: -record\n"},
		{name: "an argument", args: []string{"-records", "r", "-commit", "c", "extra"}, wantStderr: flagsWanted},
		{name: "no records", args: []string{"-commit", "c"}, wantStderr: flagsWanted},
		{
			name: "no commit outside a repository", args: []string{"-records", "r", "-dir", t.TempDir()},
			wantStderr: "measure_conditions: -commit was not given and the commit -dir is at could not be read: ",
		},
		{name: "no parallelism", args: []string{"-records", "r", "-commit", "c", "-parallel", "0"}, wantStderr: flagsWanted},
		{
			name: "a gate the recipe would refuse", args: []string{"-records", "r", "-commit", "c", "-gate", "some"},
			wantStderr: "measure_conditions: -gate \"some\" is neither all nor beyond:GOOS/GOARCH, which is what cmd/internal/conditions reads\n",
		},
		{
			name: "a mode the recipe would refuse", args: []string{"-records", "r", "-commit", "c", "-mode", "Branch"},
			wantStderr: "measure_conditions: -mode \"Branch\" is neither condition nor branch, which is what cmd/internal/conditions reads\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls []listCall
			recipe := &fakeRecipe{}
			var stdout, stderr bytes.Buffer
			if got := runTree(t.Context(), tc.args, &stdout, &stderr, fakeLister(nil, "", &calls), recipe.run); got != 2 {
				t.Fatalf("runTree() = %d, want 2", got)
			}
			if stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), tc.wantStderr) || len(calls)+len(recipe.calls) != 0 {
				t.Errorf("stdout = %q, stderr = %q, %d listing(s) and %d recipe call(s); want nothing, %q and none", stdout.String(), stderr.String(), len(calls), len(recipe.calls), tc.wantStderr)
			}
		})
	}
}

// TestRunTree_Listing_FailuresStopBeforeMeasuring verifies that a tree that
// could not be listed, and one with no package below cmd/ and internal/,
// measure nothing and fail with the reason.
func TestRunTree_Listing_FailuresStopBeforeMeasuring(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		list       lister
		wantStderr string
	}{
		{
			name: "the listing failed", list: treeLister("", errors.New("planted failure")),
			wantStderr: "measure_conditions: the packages below cmd/ and internal/ could not be listed: go list: planted failure\n",
		},
		{
			name: "nothing below cmd/ and internal/", list: treeLister("", nil),
			wantStderr: "measure_conditions: there is no package below cmd/ and internal/, so there is nothing to measure\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recipe := &fakeRecipe{}
			var stdout, stderr bytes.Buffer
			if got := runTree(t.Context(), []string{"-records", t.TempDir(), "-commit", "c"}, &stdout, &stderr, tc.list, recipe.run); got != 1 {
				t.Fatalf("runTree() = %d, want 1", got)
			}
			if stdout.Len() != 0 || stderr.String() != tc.wantStderr || len(recipe.calls) != 0 {
				t.Errorf("stdout = %q, stderr = %q after %d recipe call(s); want nothing, %q and none", stdout.String(), stderr.String(), len(recipe.calls), tc.wantStderr)
			}
		})
	}
}

// TestRunTree_EveryPackage_IsMeasuredAndSummarized verifies the whole-tree
// run end to end, two packages at a time: every package listed is measured
// once, in the module root, with the gate in its environment; the summary is
// the workflow's, a row per package in the order listed, each record below
// its own directory of -records, and the total of the packages measured,
// with the one the recipe could not measure named and left out of it; and
// stderr says what became of each package. A package gobco could not
// measure is the summary's to report, not a failure of the run.
func TestRunTree_EveryPackage_IsMeasuredAndSummarized(t *testing.T) {
	t.Parallel()
	recipe := treeRecipe()
	records := t.TempDir()
	var stdout, stderr bytes.Buffer
	args := []string{"-records", records, "-commit", "c0ffee", "-gate", "beyond:linux/amd64", "-parallel", "2", "-dir", "root"}
	if got := runTree(t.Context(), args, &stdout, &stderr, treeLister(treeListing(), nil), recipe.run); got != 0 {
		t.Fatalf("runTree() = %d, want 0; stderr:\n%s", got, stderr.String())
	}
	slices.SortFunc(recipe.calls, func(a, b recipeCall) int { return strings.Compare(a.pkg, b.pkg) })
	env := []string{"GOBCO_GATE=beyond:linux/amd64", "GOBCO_MODE=condition"}
	wantCalls := []recipeCall{{dir: "root", pkg: "./cmd/a", env: env}, {dir: "root", pkg: "./internal/b", env: env}, {dir: "root", pkg: "./internal/c", env: env}}
	if !reflect.DeepEqual(recipe.calls, wantCalls) {
		t.Errorf("recipe calls = %+v, want %+v", recipe.calls, wantCalls)
	}
	local := "`local` (" + platform + ")"
	want := summaryIntro("beyond:linux/amd64", "c0ffee") +
		"| `./cmd/a` | " + local + " | 9 of 10 | 0 | 0 | `cmd-a` |\n" +
		"| `./internal/b` | " + local + " | 3 of 4 | 1 | 1 | `internal-b` |\n" +
		"| `./internal/c` | " + local + " | not measured (exit 1) | - | - | `internal-c` |\n" +
		totalsTable("| `local` | 2 of 3 | 12 of 14 | 85.7% |") +
		"\n### Not evaluated both ways\n\n" +
		"| Package | System | File | Line | Condition | gobco says | Held |\n" +
		"| --- | --- | --- | ---: | --- | --- | --- |\n" +
		"| `./internal/b` | `local` | `b.go` | 7 | `y` | never evaluated | yes |\n" +
		"\n### Not measured\n" +
		"\n#### `./internal/c` on `local`\n\n" +
		"`cmd/internal/conditions` exited 1, which means it could not measure, and said:\n\n" +
		"```text\ngobco: gobco exited 1 on ./internal/c\n```\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}
	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	wantFirst := "measure_conditions: measuring the 3 packages below cmd/ and internal/, 2 at a time, with GOBCO_GATE=beyond:linux/amd64 and GOBCO_MODE=condition"
	if len(lines) != 4 || lines[0] != wantFirst {
		t.Fatalf("stderr lines = %q, want %q and one line per package", lines, wantFirst)
	}
	progress := slices.Sorted(slices.Values(lines[1:]))
	wantProgress := []string{
		"measure_conditions: ./cmd/a: measured (exit 0)",
		"measure_conditions: ./internal/b: measured (exit 3)",
		"measure_conditions: ./internal/c: not measured (exit 1)",
	}
	if !reflect.DeepEqual(progress, wantProgress) {
		t.Errorf("progress lines = %q, want %q in any order", progress, wantProgress)
	}
}

// TestRunTree_NoCommitGiven_NamesTheDirectorysHEAD verifies what a tree run
// given no -commit names in its summary: the commit git says HEAD is in the
// directory the tree is measured in.
func TestRunTree_NoCommitGiven_NamesTheDirectorysHEAD(t *testing.T) {
	t.Parallel()
	dir, head := repositoryAtOneCommit(t)
	recipe := treeRecipe()
	var stdout, stderr bytes.Buffer
	if got := runTree(t.Context(), []string{"-records", t.TempDir(), "-dir", dir}, &stdout, &stderr, treeLister(treeListing(), nil), recipe.run); got != 0 {
		t.Fatalf("runTree() = %d, want 0; stderr:\n%s", got, stderr.String())
	}
	if !strings.Contains(stdout.String(), head) {
		t.Errorf("the summary does not name HEAD, %s:\n%s", head, stdout.String())
	}
}

// TestHeadCommit_NoGit_IsTheLookupsFailure verifies that a host without git is
// told so, rather than that the directory is no repository.
func TestHeadCommit_NoGit_IsTheLookupsFailure(t *testing.T) {
	t.Setenv("PATH", "")
	if head, err := headCommit(t.Context(), "."); !errors.Is(err, exec.ErrNotFound) || head != "" {
		t.Errorf("headCommit = %q, %v; want no commit and git not found", head, err)
	}
}

// repositoryAtOneCommit makes a repository holding one empty commit, and
// returns its directory and that commit, skipping the test where git is not
// installed.
func repositoryAtOneCommit(t *testing.T) (dir, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is not installed here: %v", err)
	}
	dir = t.TempDir()
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "absent"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
	git := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "base")
	return dir, git("rev-parse", "HEAD")
}

// TestRunTree_Summary_IsWrittenBesideStdout verifies -summary: the file holds
// the summary stdout carries, byte for byte, and a file that cannot be
// written fails the run after the summary is printed.
func TestRunTree_Summary_IsWrittenBesideStdout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		dir  string
		want int
	}{
		{name: "written", want: 0},
		{name: "a directory that does not exist", dir: "absent", want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			summary := filepath.Join(t.TempDir(), tc.dir, "summary.md")
			var stdout, stderr bytes.Buffer
			args := []string{"-records", t.TempDir(), "-commit", "c0ffee", "-summary", summary}
			if got := runTree(t.Context(), args, &stdout, &stderr, treeLister(treeListing(), nil), treeRecipe().run); got != tc.want {
				t.Fatalf("runTree() = %d, want %d; stderr:\n%s", got, tc.want, stderr.String())
			}
			if !strings.HasPrefix(stdout.String(), summaryIntro("all", "c0ffee")) {
				t.Errorf("stdout =\n%s\nwant the summary", stdout.String())
			}
			written, err := os.ReadFile(summary) //#nosec G304 -- a file of the test's own temporary directory
			if tc.want == 0 && (err != nil || string(written) != stdout.String()) {
				t.Errorf("the summary file holds %q (%v), want what stdout carries", written, err)
			}
			if tc.want == 1 && !strings.Contains(stderr.String(), "the summary could not be written to "+summary) {
				t.Errorf("stderr = %q, want the summary named as not written", stderr.String())
			}
		})
	}
}

// TestRunTree_BranchMode_CountsBranchesThroughTheRecipe verifies the tree in
// gobco's branch mode: the mode reaches every run of the recipe beside the
// gate, and the summary is of branch coverage, read from the figure gobco
// writes in that mode, so a package whose report carries only a condition
// figure is a record the summary could not use and fails the run.
func TestRunTree_BranchMode_CountsBranchesThroughTheRecipe(t *testing.T) {
	t.Parallel()
	recipe := &fakeRecipe{
		outputs: map[string]string{
			"./cmd/a": "Branch coverage: 4/4\n",
			"./internal/b": "Branch coverage: 5/6\n" + `b.go:3:4: condition "x && y" was once true but never false` + "\n" +
				"gobco: held:\n" + `  b.go:3:4: condition "x && y" was once true but never false` + "\n",
			"./internal/c": "Condition coverage: 9/10\n",
		},
		status: map[string]int{"./cmd/a": 0, "./internal/b": 3, "./internal/c": 0},
	}
	var stdout, stderr bytes.Buffer
	args := []string{"-records", t.TempDir(), "-commit", "c0ffee", "-mode", "branch"}
	if got := runTree(t.Context(), args, &stdout, &stderr, treeLister(treeListing(), nil), recipe.run); got != 1 {
		t.Fatalf("runTree() = %d, want 1; stderr:\n%s", got, stderr.String())
	}
	for _, call := range recipe.calls {
		if want := []string{"GOBCO_GATE=all", "GOBCO_MODE=branch"}; !reflect.DeepEqual(call.env, want) {
			t.Errorf("the recipe ran over %s with %q, want %q", call.pkg, call.env, want)
		}
	}
	local := "`local` (" + platform + ")"
	const problem = "the record of ./internal/c on local cannot be read: the recipe's status says it measured, and its output carries no Branch coverage figure"
	want := "## Branch coverage, measured\n\n" +
		"`GOBCO_GATE=all` at `c0ffee`. Every figure is the one gobco printed on the runner named, through `cmd/internal/conditions`, the recipe behind `make coverage-conditions`; none is inferred from another platform. gobco counts each decision twice, once per outcome: the whole condition of an `if` or a `for`, and each case of a `switch`, so a total is twice the number of decisions. No figure fails this workflow: it is a measurement, not a gate.\n\n" +
		"| Package | System | Covered | Not both ways | Held by the gate | Raw output |\n" +
		"| --- | --- | ---: | ---: | ---: | --- |\n" +
		"| `./cmd/a` | " + local + " | 4 of 4 | 0 | 0 | `cmd-a` |\n" +
		"| `./internal/b` | " + local + " | 5 of 6 | 1 | 1 | `internal-b` |\n" +
		"| `./internal/c` | " + local + " | unreadable record | - | - | `internal-c` |\n" +
		totalsTable("| `local` | 2 of 3 | 9 of 10 | 90.0% |") +
		"\n### Not evaluated both ways\n\n" +
		"| Package | System | File | Line | Condition | gobco says | Held |\n" +
		"| --- | --- | --- | ---: | --- | --- | --- |\n" +
		"| `./internal/b` | `local` | `b.go` | 3 | `x && y` | once true but never false | yes |\n" +
		"\n### Records this summary could not use\n\n" +
		"- " + problem + "\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}
	if !strings.HasPrefix(stderr.String(), "measure_conditions: measuring the 3 packages below cmd/ and internal/, 1 at a time, with GOBCO_GATE=all and GOBCO_MODE=branch\n") ||
		!strings.HasSuffix(stderr.String(), "measure_conditions: "+problem+"\n") {
		t.Errorf("stderr =\n%s\nwant the mode named first and the unusable record last", stderr.String())
	}
}

// TestRunTree_StaleRecord_IsAProblemOfTheSummary verifies that a record an
// earlier run left for a package the tree no longer holds is not counted: the
// summary names it as a record the plan did not ask for, and the run fails,
// while every package of the tree is still measured and its own earlier
// record replaced.
func TestRunTree_StaleRecord_IsAProblemOfTheSummary(t *testing.T) {
	t.Parallel()
	records := t.TempDir()
	writeRun(t, filepath.Join(records, "cmd-gone"), recordFor("./cmd/gone", localSystem, "linux/amd64", 0), "Condition coverage: 1/2\n")
	writeRun(t, filepath.Join(records, "cmd-a"), recordFor("./cmd/a", localSystem, "linux/amd64", 1), "an earlier run\n")
	var stdout, stderr bytes.Buffer
	if got := runTree(t.Context(), []string{"-records", records, "-commit", "c"}, &stdout, &stderr, treeLister(treeListing(), nil), treeRecipe().run); got != 1 {
		t.Fatalf("runTree() = %d, want 1", got)
	}
	const problem = "a record names ./cmd/gone on local, which the plan did not ask for"
	if !strings.Contains(stdout.String(), "- "+problem+"\n") || !strings.HasSuffix(stderr.String(), "measure_conditions: "+problem+"\n") {
		t.Errorf("stdout =\n%s\nstderr =\n%s\nwant the stale record named in both", stdout.String(), stderr.String())
	}
	if got := readFile(t, filepath.Join(records, "cmd-a", outputFile)); got != "Condition coverage: 9/10\n" {
		t.Errorf("the record of ./cmd/a holds %q, want this run's output", got)
	}
}

// TestRunTree_UnwritableRecords_FailWithEveryPackagesReason verifies that a
// -records the records cannot be written below fails the run with the
// reason of each package, after all of them were run, and writes no summary.
func TestRunTree_UnwritableRecords_FailWithEveryPackagesReason(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	recipe := treeRecipe()
	var stdout, stderr bytes.Buffer
	if got := runTree(t.Context(), []string{"-records", file, "-commit", "c"}, &stdout, &stderr, treeLister(treeListing(), nil), recipe.run); got != 1 {
		t.Fatalf("runTree() = %d, want 1", got)
	}
	if stdout.Len() != 0 || len(recipe.calls) != 3 || strings.Count(stderr.String(), "mkdir "+file) != 3 {
		t.Errorf("stdout = %q, %d recipe call(s), stderr =\n%s\nwant no summary, three calls and three mkdir failures", stdout.String(), len(recipe.calls), stderr.String())
	}
}

// TestRunTree_AnInterrupt_EndsTheRunWithNoSummary verifies that a signal while
// a package is measured ends the run with the status a shell gives it: no
// other package is measured, nothing is said of the one it ended in, and no
// summary is written of a tree half measured.
func TestRunTree_AnInterrupt_EndsTheRunWithNoSummary(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(t.Context())
	recipe := treeRecipe()
	recipe.onRun = func() { cancel(runs.InterruptedError{Signal: syscall.SIGTERM}) }
	var stdout, stderr bytes.Buffer
	if got := runTree(ctx, []string{"-records", t.TempDir(), "-commit", "c"}, &stdout, &stderr, treeLister(treeListing(), nil), recipe.run); got != 143 {
		t.Errorf("runTree() = %d, want 143", got)
	}
	want := "measure_conditions: measuring the 3 packages below cmd/ and internal/, 1 at a time, with GOBCO_GATE=all and GOBCO_MODE=condition\n"
	if stdout.Len() != 0 || len(recipe.calls) != 1 || stderr.String() != want {
		t.Errorf("stdout = %q, %d recipe call(s), stderr = %q; want no summary, one call and %q", stdout.String(), len(recipe.calls), stderr.String(), want)
	}
}

// TestRunTree_AnInterruptDuringTheListing_EndsTheRunWithTheSignalsStatus
// verifies that a signal while the packages are listed ends the run with the
// status a shell gives it, whether the listing failed for it or not: nothing is
// said of the listing and no package is measured.
func TestRunTree_AnInterruptDuringTheListing_EndsTheRunWithTheSignalsStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
	}{{name: "the listing failed", err: errors.New("planted")}, {name: "the listing ended"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancelCause(t.Context())
			answer := treeLister(treeListing(), tc.err)
			list := func(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
				cancel(runs.InterruptedError{Signal: syscall.SIGTERM})
				return answer(ctx, dir, env, args...)
			}
			recipe := treeRecipe()
			var stdout, stderr bytes.Buffer
			if got := runTree(ctx, []string{"-records", t.TempDir(), "-commit", "c"}, &stdout, &stderr, list, recipe.run); got != 143 {
				t.Errorf("runTree() = %d, want 143", got)
			}
			if stdout.Len() != 0 || stderr.Len() != 0 || len(recipe.calls) != 0 {
				t.Errorf("stdout = %q, stderr = %q, %d recipe call(s); want none of them", stdout.String(), stderr.String(), len(recipe.calls))
			}
		})
	}
}

// TestRunTree_PlantedModule_MeasuresEveryPackage verifies the whole-tree
// figure issue 1667 asked for, over the planted module and its packages below
// cmd/ and internal/, listed and counted with the toolchain's own go command:
// the packages with nothing to measure are measured with nothing to measure
// and the recipe is run over the rest alone, so every package of the tree is
// in the total, which the conditionless ones add nothing to.
func TestRunTree_PlantedModule_MeasuresEveryPackage(t *testing.T) {
	t.Parallel()
	recipe := &fakeRecipe{
		outputs: map[string]string{"./internal/branchless": "Condition coverage: 2/2\n", "./internal/some": "Condition coverage: 1/2\n"},
		status:  map[string]int{"./internal/branchless": 0, "./internal/some": 0},
	}
	var stdout, stderr bytes.Buffer
	args := []string{"-records", t.TempDir(), "-commit", "c0ffee", "-dir", plantedModule}
	if got := runTree(t.Context(), args, &stdout, &stderr, goList, recipe.run); got != 0 {
		t.Fatalf("runTree() = %d, want 0; stderr:\n%s", got, stderr.String())
	}
	slices.SortFunc(recipe.calls, func(a, b recipeCall) int { return strings.Compare(a.pkg, b.pkg) })
	if len(recipe.calls) != 2 || recipe.calls[0].pkg != "./internal/branchless" || recipe.calls[1].pkg != "./internal/some" {
		t.Errorf("recipe calls = %+v, want ./internal/branchless and ./internal/some alone", recipe.calls)
	}
	local := "`local` (" + platform + ")"
	want := summaryIntro("all", "c0ffee") +
		"| `./cmd/none` | " + local + " | nothing to measure (0 of 0) | 0 | 0 | `cmd-none` |\n" +
		"| `./internal/branchless` | " + local + " | 2 of 2 | 0 | 0 | `internal-branchless` |\n" +
		"| `./internal/some` | " + local + " | 1 of 2 | 0 | 0 | `internal-some` |\n" +
		"| `./internal/testonly` | " + local + " | nothing to measure (0 of 0) | 0 | 0 | `internal-testonly` |\n" +
		totalsTable("| `local` | 4 of 4 | 3 of 4 | 75.0% |")
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}
	progress := slices.Sorted(slices.Values(strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")[1:]))
	wantProgress := []string{
		"measure_conditions: ./cmd/none: measured, nothing to measure (no condition, the recipe not run)",
		"measure_conditions: ./internal/branchless: measured (exit 0)",
		"measure_conditions: ./internal/some: measured (exit 0)",
		"measure_conditions: ./internal/testonly: measured, nothing to measure (no condition, the recipe not run)",
	}
	if !reflect.DeepEqual(progress, wantProgress) {
		t.Errorf("progress lines = %q, want %q in any order", progress, wantProgress)
	}
}
