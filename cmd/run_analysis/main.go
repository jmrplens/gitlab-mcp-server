// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const toolName = "run_analysis"

// rule is the line the suite's banner is drawn with.
var rule = strings.Repeat("=", 60)

// exitProcess ends the process with a status; a test stands in for it.
var exitProcess = os.Exit

func main() {
	exitProcess(runMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// runStep runs argv and returns what it wrote to stdout and stderr together,
// with its exit status, or an error when it could not be started. A test
// stands in for it.
var runStep = func(ctx context.Context, argv []string) ([]byte, int, error) {
	program, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, 0, fmt.Errorf("%s is not on PATH: %w", argv[0], err)
	}
	cmd := exec.CommandContext(ctx, program, argv[1:]...) //#nosec G204 -- the steps of steps.go, with the settings the Makefile handed over
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return output.Bytes(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return output.Bytes(), 0, err
	}
	return output.Bytes(), 0, nil
}

// options is the command line read.
type options struct {
	settings
	goVersion string
	report    string
	chosen    []int
}

// runMain runs the suite, or writes the report, as the command line says.
func runMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts, ok := parseArgs(args, stderr)
	if !ok {
		return 2
	}
	steps := analysisSteps(opts.settings)
	if opts.report != "" {
		return writeReport(ctx, opts, steps, stdout, stderr)
	}
	return runSuite(ctx, opts, steps, stdout)
}

// parseArgs reads the command line, printing why it cannot be used when it
// cannot.
func parseArgs(args []string, stderr io.Writer) (options, bool) {
	flags := flag.NewFlagSet(toolName, flag.ContinueOnError)
	flags.SetOutput(stderr)
	var opts options
	flags.StringVar(&opts.make, "make", "make", "the make a step that runs a target runs it with ($(MAKE) in the Makefile)")
	flags.StringVar(&opts.tags, "tags", "", "the build tags of the Go steps, comma-separated (GO_ANALYSIS_TAGS)")
	packages := flags.String("packages", "./...", "the packages of the Go steps, separated by spaces (GO_ANALYSIS_PKGS)")
	mdEscaping := flags.String("md-escaping-args", "", "the arguments of the Markdown escaping gate, separated by spaces (MD_ESCAPING_ARGS)")
	flags.StringVar(&opts.goVersion, "go-version", "", "the Go version go.mod names, printed in the banner")
	flags.StringVar(&opts.report, "report", "", "write the report to this file instead of running the gate")
	chosen := flags.String("steps", "", "the steps the report holds, by number, comma-separated; every step when empty")
	if flags.Parse(args) != nil {
		return options{}, false
	}
	opts.packages = strings.Fields(*packages)
	opts.mdEscaping = strings.Fields(*mdEscaping)
	var problem error
	switch {
	case flags.NArg() > 0:
		problem = fmt.Errorf("takes no arguments, and was given %q", flags.Args())
	case opts.tags == "" || len(opts.packages) == 0 || opts.make == "":
		problem = errors.New("needs -tags, -packages and -make, which the Makefile gives")
	case *chosen != "" && opts.report == "":
		problem = errors.New("-steps chooses what the report holds, and -report is not given")
	default:
		opts.chosen, problem = parseChosen(*chosen, len(analysisSteps(opts.settings)))
	}
	if problem != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, problem)
		return options{}, false
	}
	return opts, true
}

// parseChosen reads -steps: step numbers from 1 to total, comma-separated,
// each once. Empty chooses every step.
func parseChosen(list string, total int) ([]int, error) {
	if list == "" {
		chosen := make([]int, total)
		for i := range chosen {
			chosen[i] = i + 1
		}
		return chosen, nil
	}
	var chosen []int
	seen := map[int]bool{}
	for field := range strings.SplitSeq(list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n < 1 || n > total || seen[n] {
			return nil, fmt.Errorf("-steps %q is not a list of distinct step numbers from 1 to %d", list, total)
		}
		seen[n] = true
		chosen = append(chosen, n)
	}
	return chosen, nil
}

// runSuite runs every step, printing each one's verdict, and returns 1 when
// any failed.
func runSuite(ctx context.Context, opts options, steps []step, stdout io.Writer) int {
	fmt.Fprintln(stdout, rule)
	fmt.Fprintln(stdout, " Static Analysis Suite - gitlab-mcp-server")
	fmt.Fprintln(stdout, rule)
	fmt.Fprintf(stdout, "Go toolchain: %s (go.mod: %s)\n", os.Getenv("GOTOOLCHAIN"), opts.goVersion)
	fmt.Fprintf(stdout, "Go analysis packages: %s\n", strings.Join(opts.packages, " "))
	fmt.Fprintf(stdout, "Go analysis build tags: %s\n\n", opts.tags)
	failed := false
	for i, s := range steps {
		fmt.Fprintf(stdout, "[%d/%d] %s\n", i+1, len(steps), s.label)
		output, code, err := runStep(ctx, s.argv)
		switch {
		case err != nil:
			writeOutput(stdout, output)
			fmt.Fprintf(stdout, "FAIL (%v)\n", err)
			failed = true
		case code != 0:
			writeOutput(stdout, output)
			fmt.Fprintf(stdout, "FAIL (exit %d)\n", code)
			failed = true
		default:
			fmt.Fprintln(stdout, "OK")
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintln(stdout, rule)
	if failed {
		fmt.Fprintln(stdout, "Analysis failed. Review findings above.")
		fmt.Fprintln(stdout, rule)
		return 1
	}
	fmt.Fprintln(stdout, "Analysis complete. All tools passed.")
	fmt.Fprintln(stdout, rule)
	return 0
}

// writeOutput prints what a step wrote, ending it with a newline when it
// does not end with one.
func writeOutput(w io.Writer, output []byte) {
	if len(output) == 0 {
		return
	}
	_, _ = w.Write(output)
	if output[len(output)-1] != '\n' {
		fmt.Fprintln(w)
	}
}

// writeReport runs the chosen steps and writes each one's output as a section
// of the report, whatever it answered.
func writeReport(ctx context.Context, opts options, steps []step, stdout, stderr io.Writer) int {
	var report bytes.Buffer
	report.WriteString("# Static Analysis Report - gitlab-mcp-server\n")
	fmt.Fprintf(&report, "# Go analysis packages: %s\n", strings.Join(opts.packages, " "))
	fmt.Fprintf(&report, "# Go analysis build tags: %s\n\n", opts.tags)
	for _, n := range opts.chosen {
		s := steps[n-1]
		fmt.Fprintf(stdout, "[%d/%d] %s\n", n, len(steps), s.label)
		output, code, err := runStep(ctx, s.argv)
		fmt.Fprintf(&report, "## %d. %s\n\n```text\n", n, s.label)
		writeOutput(&report, output)
		switch {
		case err != nil:
			fmt.Fprintf(&report, "could not run: %v\n", err)
		case code != 0:
			fmt.Fprintf(&report, "exit %d\n", code)
		}
		report.WriteString("```\n\n")
	}
	err := os.MkdirAll(filepath.Dir(opts.report), 0o750)
	if err == nil {
		err = os.WriteFile(opts.report, report.Bytes(), 0o600)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: the report could not be written: %v\n", toolName, err)
		return 1
	}
	fmt.Fprintf(stdout, "Report saved to %s\n", opts.report)
	return 0
}
