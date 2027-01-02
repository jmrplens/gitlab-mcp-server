// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/standin"
)

func TestMain(m *testing.M) {
	// A copy of this binary standing in for a gate plays its part and exits
	// here.
	standin.Main()
	os.Exit(m.Run())
}

// baseArgs is the command line the Makefile hands the runner.
var baseArgs = []string{"-make", "gmake", "-tags", "e2e,httpe2e", "-packages", "./a/... ./b/...", "-md-escaping-args", "-contexts all", "-go-version", "1.27.5"}

// fakeAnswer is what a stand-in runStep answers for one step.
type fakeAnswer struct {
	output string
	code   int
	err    error
}

// fakeSteps replaces runStep for the test with one that answers by the
// step's argv joined with spaces, OK and empty for any other, and returns the
// argv of every step it was asked to run.
func fakeSteps(t *testing.T, answers map[string]fakeAnswer) *[][]string {
	t.Helper()
	previous := runStep
	t.Cleanup(func() { runStep = previous })
	var ran [][]string
	runStep = func(_ context.Context, argv []string) ([]byte, int, error) {
		ran = append(ran, argv)
		answer := answers[strings.Join(argv, " ")]
		return []byte(answer.output), answer.code, answer.err
	}
	return &ran
}

// TestRunMain_EveryStepPasses_PrintsOKForEachAndExitsZero runs the suite with
// every step passing: each is printed with its number out of the total and
// OK, and the run ends with the passing banner.
func TestRunMain_EveryStepPasses_PrintsOKForEachAndExitsZero(t *testing.T) {
	ran := fakeSteps(t, nil)
	var stdout, stderr bytes.Buffer
	if code := runMain(t.Context(), baseArgs, &stdout, &stderr); code != 0 {
		t.Fatalf("runMain = %d, want 0; stderr %q", code, stderr.String())
	}
	total := len(analysisSteps(settings{}))
	if len(*ran) != total {
		t.Errorf("ran %d steps, want %d", len(*ran), total)
	}
	missing := lacking(stdout.String(),
		"Go analysis packages: ./a/... ./b/...\n",
		"Go analysis build tags: e2e,httpe2e\n",
		"(go.mod: 1.27.5)\n",
		"[1/40] golangci-lint config verify\nOK\n",
		"[40/40] discovery metadata (META-001)\nOK\n",
		"Analysis complete. All tools passed.\n",
	)
	if len(missing) > 0 {
		t.Errorf("stdout does not hold %q:\n%s", missing, stdout.String())
	}
}

// lacking returns the parts text does not hold.
func lacking(text string, parts ...string) []string {
	var missing []string
	for _, part := range parts {
		if !strings.Contains(text, part) {
			missing = append(missing, part)
		}
	}
	return missing
}

// TestRunMain_AFailingStep_PrintsItsOutputAndTheRestStillRun runs the suite
// with one step exiting 3 and another that could not start: each is printed
// with what it wrote and FAIL, every later step still runs, and the run exits
// 1.
func TestRunMain_AFailingStep_PrintsItsOutputAndTheRestStillRun(t *testing.T) {
	ran := fakeSteps(t, map[string]fakeAnswer{
		"golangci-lint config verify":        {output: "config: bad key", code: 3},
		"golangci-lint fmt --diff":           {output: "partial\n", err: errors.New("golangci-lint is not on PATH")},
		"go run ./cmd/audit_tenancy/ -check": {code: 1},
	})
	var stdout, stderr bytes.Buffer
	if code := runMain(t.Context(), baseArgs, &stdout, &stderr); code != 1 {
		t.Fatalf("runMain = %d, want 1", code)
	}
	if len(*ran) != len(analysisSteps(settings{})) {
		t.Errorf("ran %d steps, want every step after a failure too", len(*ran))
	}
	missing := lacking(stdout.String(),
		"[1/40] golangci-lint config verify\nconfig: bad key\nFAIL (exit 3)\n",
		"[2/40] golangci-lint fmt\npartial\nFAIL (golangci-lint is not on PATH)\n",
		"[23/40] tenant policy declared once\nFAIL (exit 1)\n",
		"[3/40] golangci-lint run\nOK\n",
		"Analysis failed. Review findings above.\n",
	)
	if len(missing) > 0 {
		t.Errorf("stdout does not hold %q:\n%s", missing, stdout.String())
	}
}

// TestAnalysisSteps_Settings_ReachTheirSteps holds the steps to the numbers
// the documentation names them by and to the settings the Makefile hands
// over: the make a target runs with, the tags and packages of the Go steps
// and the escaping gate's arguments.
func TestAnalysisSteps_Settings_ReachTheirSteps(t *testing.T) {
	steps := analysisSteps(settings{make: "gmake", tags: "e2e", packages: []string{"./a/...", "./b/..."}, mdEscaping: []string{"-x", "y"}})
	tests := []struct {
		number int
		label  string
		argv   string
	}{
		{3, "golangci-lint run", "golangci-lint run --build-tags e2e ./a/... ./b/..."},
		{5, "govulncheck", "govulncheck -tags e2e ./a/... ./b/..."},
		{10, "Markdown escaping", "go run ./cmd/audit_md_escaping -check -x y"},
		{12, "pinned GraphQL schemas, gitlab.com's and the release's", "gmake --no-print-directory check-graphql-schema"},
		{23, "tenant policy declared once", "go run ./cmd/audit_tenancy/ -check"},
		{24, "recorded Orbit answers", "go run ./cmd/gen_orbit_record/ -check"},
		{34, "copyright and license headers", "go run ./cmd/audit_file_headers/"},
		{36, "the OpenVEX document against the dependency set", "go run ./cmd/audit_vex/ -tags e2e ./a/... ./b/..."},
		{40, "discovery metadata (META-001)", "go run ./cmd/audit_discovery_completeness/ -gaps-only -check"},
	}
	if len(steps) != 40 {
		t.Fatalf("the suite has %d steps, and the documentation numbers them out of 40", len(steps))
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			got := steps[tt.number-1]
			if got.label != tt.label || strings.Join(got.argv, " ") != tt.argv {
				t.Errorf("step %d = %q %q, want %q %q", tt.number, got.label, got.argv, tt.label, tt.argv)
			}
		})
	}
}

// TestRunMain_Report_WritesEveryChosenStepWhateverItAnswered writes the
// report of three steps, one failing and one that could not start: each is a
// section with its output, the run exits 0, and no other step runs.
func TestRunMain_Report_WritesEveryChosenStepWhateverItAnswered(t *testing.T) {
	ran := fakeSteps(t, map[string]fakeAnswer{
		"golangci-lint config verify":                             {output: "fine\n"},
		"golangci-lint fmt --diff":                                {output: "-a\n+b", code: 1},
		"npx markdownlint-cli2 **/*.{md,mdx} #plan #node_modules": {err: errors.New("npx is not on PATH")},
	})
	report := filepath.Join(t.TempDir(), "analysis", "report.txt")
	args := append(slices.Clone(baseArgs), "-report", report, "-steps", "1, 2,6")
	var stdout, stderr bytes.Buffer
	if code := runMain(t.Context(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("runMain = %d, want 0; stderr %q", code, stderr.String())
	}
	if len(*ran) != 3 {
		t.Errorf("ran %d steps, want the 3 chosen", len(*ran))
	}
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Static Analysis Report - gitlab-mcp-server\n" +
		"# Go analysis packages: ./a/... ./b/...\n" +
		"# Go analysis build tags: e2e,httpe2e\n\n" +
		"## 1. golangci-lint config verify\n\n```text\nfine\n```\n\n" +
		"## 2. golangci-lint fmt\n\n```text\n-a\n+b\nexit 1\n```\n\n" +
		"## 6. markdownlint\n\n```text\ncould not run: npx is not on PATH\n```\n\n"
	if string(data) != want {
		t.Errorf("report =\n%s\nwant\n%s", data, want)
	}
	if !strings.Contains(stdout.String(), "Report saved to "+report) {
		t.Errorf("stdout %q does not name the report", stdout.String())
	}
}

// TestRunMain_Report_AFileThatCannotBeWritten_ExitsOne asks for a report under
// a regular file, which no directory can be made under.
func TestRunMain_Report_AFileThatCannotBeWritten_ExitsOne(t *testing.T) {
	fakeSteps(t, nil)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	args := append(slices.Clone(baseArgs), "-report", filepath.Join(blocker, "report.txt"), "-steps", "1")
	var stdout, stderr bytes.Buffer
	if code := runMain(t.Context(), args, &stdout, &stderr); code != 1 {
		t.Fatalf("runMain = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "the report could not be written") {
		t.Errorf("stderr %q does not say why", stderr.String())
	}
}

// TestRunMain_CommandLine_RefusesWhatItCannotUse holds each command line the
// runner cannot use to exit 2 with the reason, before any step runs.
func TestRunMain_CommandLine_RefusesWhatItCannotUse(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"an unknown flag", []string{"-nope"}, "flag provided but not defined"},
		{"an argument", append(slices.Clone(baseArgs), "extra"), "takes no arguments"},
		{"no tags", []string{"-packages", "./..."}, "needs -tags"},
		{"no packages", []string{"-tags", "e2e", "-packages", " "}, "needs -tags"},
		{"no make", []string{"-tags", "e2e", "-make", ""}, "needs -tags"},
		{"steps without a report", append(slices.Clone(baseArgs), "-steps", "1"), "-report is not given"},
		{"a step out of range", append(slices.Clone(baseArgs), "-report", "r", "-steps", "41"), "from 1 to 40"},
		{"a step below the first", append(slices.Clone(baseArgs), "-report", "r", "-steps", "0"), "from 1 to 40"},
		{"a step twice", append(slices.Clone(baseArgs), "-report", "r", "-steps", "2,2"), "distinct"},
		{"a step that is not a number", append(slices.Clone(baseArgs), "-report", "r", "-steps", "one"), "distinct"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := fakeSteps(t, nil)
			var stdout, stderr bytes.Buffer
			if code := runMain(t.Context(), tt.args, &stdout, &stderr); code != 2 {
				t.Errorf("runMain = %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr %q does not hold %q", stderr.String(), tt.want)
			}
			if len(*ran) != 0 {
				t.Errorf("ran %d steps on a command line it refused", len(*ran))
			}
		})
	}
}

// TestRunStep_AProgramOnPath_AnswersWithItsOutputAndStatus runs a stand-in
// gate found on PATH: what it wrote to stdout and stderr comes back together
// with its exit status.
func TestRunStep_AProgramOnPath_AnswersWithItsOutputAndStatus(t *testing.T) {
	dir := t.TempDir()
	standin.Write(t, dir, "gate", standin.Spec{Stdout: "found\n", Stderr: "warned\n", Exit: 3})
	t.Setenv("PATH", dir)
	output, code, err := runStep(t.Context(), []string{"gate", "-check"})
	if err != nil || code != 3 {
		t.Fatalf("runStep = %d, %v, want 3 and no error", code, err)
	}
	if !strings.Contains(string(output), "found\n") || !strings.Contains(string(output), "warned\n") {
		t.Errorf("output %q does not hold stdout and stderr", output)
	}
	standin.Write(t, dir, "passing", standin.Spec{})
	if _, code, err = runStep(t.Context(), []string{"passing"}); err != nil || code != 0 {
		t.Errorf("runStep of a passing gate = %d, %v, want 0 and no error", code, err)
	}
}

// TestRunStep_AProgramItCannotStart_IsAnError covers the two ways a step does
// not run: its program is not on PATH, and its context ended before it
// started.
func TestRunStep_AProgramItCannotStart_IsAnError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, _, err := runStep(t.Context(), []string{"absent-gate"}); err == nil || !strings.Contains(err.Error(), "absent-gate is not on PATH") {
		t.Errorf("runStep of a program not on PATH = %v, want it named", err)
	}
	standin.Write(t, dir, "gate", standin.Spec{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := runStep(ctx, []string{"gate"}); !errors.Is(err, context.Canceled) {
		t.Errorf("runStep under an ended context = %v, want context.Canceled", err)
	}
}

// TestMain_HandsTheExitCodeToTheProcess covers main itself through the exit
// seam, with a command line it refuses.
func TestMain_HandsTheExitCodeToTheProcess(t *testing.T) {
	previousArgs, previousExit := os.Args, exitProcess
	t.Cleanup(func() { os.Args, exitProcess = previousArgs, previousExit })
	os.Args = []string{toolName, "-nope"}
	code := -1
	exitProcess = func(c int) { code = c }
	main()
	if code != 2 {
		t.Fatalf("main exited %d, want 2", code)
	}
}
