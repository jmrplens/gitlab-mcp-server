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
	"strings"
	"sync"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/recipe"
)

// localSystem is what a tree measured on the machine at hand names its
// system in its records and its summary, since no runner label describes it.
const localSystem = "local"

// headCommit reads the commit HEAD names in the repository at dir, for a
// tree run given no -commit. It is a variable so a test can answer for git.
var headCommit = func(ctx context.Context, dir string) (string, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, git, "rev-parse", "--verify", "HEAD") //#nosec G204 -- git from PATH, with fixed arguments
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// runTree measures every package below cmd/ and internal/ on the machine at
// hand, in the -mode it is given, and writes the summary the workflow's
// summary job would, the total included, to stdout, and to the file -summary
// names as well: the one command that reproduces the whole-tree figure
// without a dispatch. The records are left
// below -records, one directory per package, and a record left there by an
// earlier run is replaced. -parallel packages are measured at once; each
// run's output goes to its record alone, and stderr says what became of each
// package as it finishes.
//
// It returns 2 for a usage error, 1 when the packages could not be listed, a
// record could not be written, or the summary found a record it could not
// use, a signal's status, with no summary, when one ended the run, and 0
// otherwise, whatever the figures say and however many packages gobco could
// not measure, which the summary names with the reason.
func runTree(ctx context.Context, args []string, stdout, stderr io.Writer, list lister, run recipeRunner) int {
	flags := flag.NewFlagSet("tree", flag.ContinueOnError)
	flags.SetOutput(stderr)
	records := flags.String("records", "", "directory each package's record and raw output are written below, one directory per package")
	commit := flags.String("commit", "", "the commit the tree is at, which the summary names (default: what git says HEAD is in -dir)")
	gate := flags.String("gate", "all", "the GOBCO_GATE the recipe runs with: all or beyond:GOOS/GOARCH")
	mode := flags.String("mode", defaultMode, "the GOBCO_MODE the recipe runs with: condition or branch")
	parallel := flags.Int("parallel", 1, "how many packages are measured at once")
	dir := flags.String("dir", ".", "module root the packages are looked for and measured in")
	summary := flags.String("summary", "", "a file the summary is written to as well as stdout")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 || *records == "" || *parallel < 1 {
		fmt.Fprintf(stderr, "%s: tree takes a non-empty -records, a -parallel of at least 1, and no arguments\n", toolName)
		return 2
	}
	if *commit == "" {
		head, err := headCommit(ctx, *dir)
		if err != nil {
			fmt.Fprintf(stderr, "%s: -commit was not given and the commit -dir is at could not be read: %v\n", toolName, err)
			return 2
		}
		*commit = head
	}
	if !gatePattern.MatchString(*gate) {
		fmt.Fprintf(stderr, "%s: -gate %q is neither all nor beyond:GOOS/GOARCH, which is what cmd/internal/conditions reads\n", toolName, *gate)
		return 2
	}
	if refuseMode(stderr, *mode) {
		return 2
	}
	packages, err := treePackages(ctx, *dir, list)
	if ended, interrupted := recipe.Status(ctx); interrupted {
		return ended
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: the packages below cmd/ and internal/ could not be listed: %v\n", toolName, err)
		return 1
	}
	if len(packages) == 0 {
		fmt.Fprintf(stderr, "%s: there is no package below cmd/ and internal/, so there is nothing to measure\n", toolName)
		return 1
	}
	fmt.Fprintf(stderr, "%s: measuring the %d packages below cmd/ and internal/, %d at a time, with GOBCO_GATE=%s and GOBCO_MODE=%s\n", toolName, len(packages), *parallel, *gate, *mode)
	m := measurer{run: run, list: list, dir: *dir, system: localSystem, records: *records, env: []string{"GOBCO_GATE=" + *gate, "GOBCO_MODE=" + *mode}, mode: *mode}
	err = measureAll(ctx, m, packages, *parallel, stderr)
	if ended, interrupted := recipe.Status(ctx); interrupted {
		return ended
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	runs := make([]packageRun, 0, len(packages))
	for _, pkg := range packages {
		runs = append(runs, packageRun{Package: pkg, System: localSystem})
	}
	recs, problems := readRecords(*records)
	outcomes, more := join(runs, recs, *mode)
	problems = append(problems, more...)
	var rendered bytes.Buffer
	render(&rendered, *gate, *mode, *commit, outcomes, problems)
	_, _ = stdout.Write(rendered.Bytes())
	if *summary != "" {
		if err = os.WriteFile(*summary, rendered.Bytes(), 0o600); err != nil {
			problems = append(problems, fmt.Sprintf("the summary could not be written to %s: %v", *summary, err))
		}
	}
	for _, problem := range problems {
		fmt.Fprintf(stderr, "%s: %s\n", toolName, problem)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

// measureAll measures the packages with m, parallel at a time, and says on
// progress what became of each as it finishes. Every package is measured, but
// for those left when ctx is done, and every one that could not be recorded is
// returned as an error at the end, in the order they finished.
func measureAll(ctx context.Context, m measurer, packages []string, parallel int, progress io.Writer) error {
	var (
		mu       sync.Mutex
		failures []error
		wg       sync.WaitGroup
	)
	work := make(chan string)
	for range parallel {
		wg.Go(func() {
			for pkg := range work {
				if ctx.Err() != nil {
					continue
				}
				status, nothing, err := measurePackage(ctx, m, pkg, io.Discard)
				mu.Lock()
				if err != nil {
					failures = append(failures, err)
				} else if ctx.Err() == nil {
					fmt.Fprintf(progress, "%s: %s: %s\n", toolName, pkg, verdict(status, nothing))
				}
				mu.Unlock()
			}
		})
	}
	for _, pkg := range packages {
		work <- pkg
	}
	close(work)
	wg.Wait()
	return errors.Join(failures...)
}
