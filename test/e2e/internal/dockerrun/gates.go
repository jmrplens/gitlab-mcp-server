// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// gates.go hands a run to the two gates cmd/audit_e2e_coverage holds it to,
// and keeps the stamps that say a complete run wrote a statement profile.
//
// The release gate (-check-release) stops a run before go test when the
// GitLab it booted is newer than the release the fine-grained action table
// was recorded from; its rule is internal/testutil/e2erelease, the one the
// harness refuses a self-hosted run with, so both stop on the same releases
// with the same words. Asking after the boot costs a stale table the minutes
// the boot took rather than the whole suite, which would otherwise pass with
// every fine-grained session in phase A. A complete run is held to the
// table's own release alone, so an older GitLab, which an ordinary run tests
// in phase A, stops it there as well.
//
// The skip gate (-check-skips) holds a complete run's skips to the ones
// cmd/audit_e2e_coverage/skip_declarations.go declares for its runtime, and a
// final pass to having passed the scenario a runs-last declaration excuses.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The names a pass's statement profile and its stamp are written under, after
// the pass's report stem, and the suffix a stamp carries until the run is
// known to be complete. cmd/merge_coverage reads them back under these names
// (stampPath there), and its tests hold the two spellings to each other.
const (
	coverProfileSuffix = "-coverprofile.out"
	stampSuffix        = "-coverprofile.complete"
	pendingSuffix      = ".pending"
)

// programFile is the file a program built for goos is written to: go build -o
// writes exactly the name it is given, and Windows starts no file without an
// executable extension.
func programFile(name, goos string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

// runAuditE2ECoverage builds cmd/audit_e2e_coverage from the repository root
// into a directory of its own, runs it with the arguments given, its output
// going to out, and returns the status it exits with, removing the directory
// whatever happened. The gates give 2 a meaning of their own, an input they
// could not judge, which go run would lose: it reports a program that failed
// as its own status 1, the gates' answer for a finding. A command that does
// not build returns go's status and runs nothing.
func (o *orchestrator) runAuditE2ECoverage(ctx context.Context, out io.Writer, args ...string) int {
	dir, err := os.MkdirTemp("", "audit_e2e_coverage")
	if err != nil {
		fmt.Fprintf(out, "ERROR: %v\n", err)
		return 1
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, programFile("audit_e2e_coverage", runtime.GOOS))
	status, err := o.exec.run(ctx, command{
		name: "go", args: []string{"build", "-o", binary, "./cmd/audit_e2e_coverage/"},
		dir: o.root, env: o.environ(), stdout: out, stderr: out,
	})
	if err != nil {
		fmt.Fprintf(out, "ERROR: go could not be started: %v\n", err)
		return 1
	}
	if status != 0 {
		return status
	}
	status, err = o.exec.run(ctx, command{name: binary, args: args, dir: o.root, env: o.environ(), stdout: out, stderr: out})
	if err != nil {
		fmt.Fprintf(out, "ERROR: %v\n", err)
		return 1
	}
	return status
}

// gateRelease asks the release gate about the version the instance reported
// and returns its status: 0 when the run may go ahead, 1 when the release is
// newer than both states a grant is judged in, 2 when the version could not
// be read. It is handed what testedGitLabVersion returned, "<version>
// (revision <revision>)" or "unknown (<reason>)", and passes the first word,
// so an instance that did not answer its version stops the run. A complete
// run adds -complete, which holds it to the table's own release alone: an
// older release and the prerelease right after the table's stop it with 1
// too, naming the image that pins the table's release (issue 2144).
func (o *orchestrator) gateRelease(ctx context.Context, tested string, complete bool) int {
	version, _, _ := strings.Cut(tested, " ")
	args := []string{"-check-release", "-gitlab-version", version}
	if complete {
		args = append(args, "-complete")
	}
	return o.runAuditE2ECoverage(ctx, io.MultiWriter(o.stdout), args...)
}

// gateSkips runs the skip gate over the go test -json stream of one run,
// printing what it finds and appending the same to the run's saved output,
// and returns its status: 0 when every skip is declared and every declaration
// was needed, 1 when not, 2 when the stream could not be judged. A run that
// made a final pass names that pass's stream too, which the gate reads as
// -final-results; a path with no stream there is a final pass that never ran.
func (o *orchestrator) gateSkips(ctx context.Context, edition, results, output, final string) int {
	args := []string{"-check-skips", "-runtime", edition, "-results", results}
	if final != "" {
		args = append(args, "-final-results", final)
	}
	saved, err := os.OpenFile(output, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304,G703 -- the run's own saved output.
	if err != nil {
		fmt.Fprintf(o.stderr, "ERROR: opening %s: %v\n", output, err)
		return 1
	}
	defer saved.Close()
	return o.runAuditE2ECoverage(ctx, io.MultiWriter(o.stdout, saved), args...)
}

// stampCompleteRun writes the stamp of the packages E2E_COVERPKG names as the
// tree holds them right before a pass of a complete run builds its test
// binaries: cmd/merge_coverage -stamp, the SHA-256 of every source file of
// those packages and of nothing else the pass builds. It is written under the
// stamp's name with .pending after it, which keepCompleteRunStamps changes
// once the run is known to be complete. A pass it cannot stamp is said so and
// left without a stamp, which does not fail the run: only the record needs
// the stamp, and it refuses a profile that has none. It reports whether the
// pass was stamped, since what a failed stamp left behind is not always
// removed and must never be given the stamp's name.
func (o *orchestrator) stampCompleteRun(ctx context.Context, packages, stamp string) bool {
	pending := stamp + pendingSuffix
	status, err := o.exec.run(ctx, command{
		name: "go", args: []string{"run", "./cmd/merge_coverage/", "-packages", packages, "-stamp", pending},
		dir: o.root, env: o.environ(), stdout: o.stdout, stderr: o.stderr,
	})
	if err != nil || status != 0 {
		fmt.Fprintln(o.stderr, "WARNING: the sources this pass measures could not be stamped, so make e2e-support-coverage-record will refuse its profile")
		if removeErr := removeFile(pending); removeErr != nil {
			fmt.Fprintf(o.stderr, "WARNING: the unfinished stamp could not be removed: %v\n", removeErr)
		}
		return false
	}
	return true
}

// keepCompleteRunStamps gives each pending stamp of a run the stamp's own
// name when the run ended with status 0, which for a complete run means its
// main pass passed, and its final pass on a runtime that has one, and the gate
// held every skip to a declaration, and removes it otherwise. A stamp beside a
// run profile therefore says a complete run wrote the profile from the sources
// it lists. One it could neither name nor remove is said so and does not fail
// the run: nothing reads a pending stamp, and the record refuses a profile
// with none.
func (o *orchestrator) keepCompleteRunStamps(status int, stamps ...string) {
	for _, stamp := range stamps {
		pending := stamp + pendingSuffix
		if _, err := os.Stat(pending); errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- a stamp the run itself names.
			continue
		}
		if status != 0 {
			if err := removeFile(pending); err != nil {
				fmt.Fprintf(o.stderr, "WARNING: the stamp of a run that was not complete could not be removed: %v\n", err)
			}
			continue
		}
		if err := os.Rename(pending, stamp); err != nil { // #nosec G703 -- a stamp the run itself names.
			fmt.Fprintf(o.stderr, "WARNING: a complete run's stamp could not be given its name, so make e2e-support-coverage-record will refuse the profile beside it: %v\n", err)
		}
	}
}
