// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// auditGo answers the two commands runAuditE2ECoverage runs: go build, with
// buildStatus, and the binary it built, which writes a finding and exits with
// auditStatus.
func auditGo(buildStatus, auditStatus int) func(c command) fakeAnswer {
	return func(c command) fakeAnswer {
		if c.name == "go" {
			if buildStatus != 0 {
				return fakeAnswer{stderr: "a build error on stderr\n", status: buildStatus}
			}
			return fakeAnswer{}
		}
		return fakeAnswer{stdout: strings.Join(c.args, " ") + "\n", stderr: "a finding on stderr\n", status: auditStatus}
	}
}

// builtBinary returns the binary go build was asked to write, and checks that
// the directory it was written into is gone.
func builtBinary(t *testing.T, to *testOrchestrator) string {
	t.Helper()
	build := to.runner.calls[0]
	if build.name != "go" || build.dir != to.root || !slices.Equal(build.args[3:], []string{"./cmd/audit_e2e_coverage/"}) {
		t.Fatalf("first command = %q in %s, want go build of cmd/audit_e2e_coverage from the root", commandLine(build), build.dir)
	}
	binary := build.args[2]
	if _, err := os.Stat(filepath.Dir(binary)); !os.IsNotExist(err) {
		t.Fatalf("the build directory %s was left behind", filepath.Dir(binary))
	}
	return binary
}

// TestProgramFile_EachSystem_NamesAFileItStarts holds the name a gate is built
// under to one the system starts: with .exe on Windows, as it is elsewhere.
func TestProgramFile_EachSystem_NamesAFileItStarts(t *testing.T) {
	for goos, want := range map[string]string{"windows": "audit.exe", "darwin": "audit", "linux": "audit"} {
		t.Run(goos, func(t *testing.T) {
			if got := programFile("audit", goos); got != want {
				t.Errorf("programFile(audit, %s) = %q, want %q", goos, got, want)
			}
		})
	}
}

// TestGateSkips_Command_IsBuiltAndRunFromTheRoot holds the skip gate to
// building cmd/audit_e2e_coverage, running it from the repository root over
// the run's stream, and appending its verdict to the saved output.
func TestGateSkips_Command_IsBuiltAndRunFromTheRoot(t *testing.T) {
	cases := []struct {
		name, final, wantArgs string
	}{
		{name: "main pass alone", wantArgs: "-check-skips -runtime ce -results /reports/e2e-ce-log.json"},
		{
			name: "final pass stream", final: "/reports/e2e-ce-final-log.json",
			wantArgs: "-check-skips -runtime ce -results /reports/e2e-ce-log.json -final-results /reports/e2e-ce-final-log.json",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, auditGo(0, 0))
			output := filepath.Join(t.TempDir(), "e2e-ce-output.txt")
			writeFile(t, output, "the tests' own output\n")
			if status := to.gateSkips(context.Background(), "ce", "/reports/e2e-ce-log.json", output, tc.final); status != 0 {
				t.Fatalf("gateSkips = %d, want 0", status)
			}
			binary := builtBinary(t, to)
			audit := to.runner.calls[1]
			if audit.name != binary || audit.dir != to.root || strings.Join(audit.args, " ") != tc.wantArgs {
				t.Fatalf("audit = %q in %s, want %s %s in %s", commandLine(audit), audit.dir, binary, tc.wantArgs, to.root)
			}
			saved, _ := os.ReadFile(output)
			if want := "the tests' own output\n" + tc.wantArgs + "\na finding on stderr\n"; string(saved) != want {
				t.Fatalf("saved output = %q, want %q", saved, want)
			}
			if !strings.Contains(to.out.String(), "a finding on stderr") {
				t.Fatalf("stdout = %q, want the verdict printed too", to.out.String())
			}
		})
	}
}

// TestGateSkips_Status_IsTheCommandsOwn holds the gate to answering with the
// status the command exits with, 2 included, which go run would have turned
// into 1, and to a command that does not build failing the gate with its
// error saved.
func TestGateSkips_Status_IsTheCommandsOwn(t *testing.T) {
	cases := []struct {
		name                     string
		buildStatus, auditStatus int
		want                     int
		saved                    string
	}{
		{name: "pass", want: 0},
		{name: "finding", auditStatus: 1, want: 1},
		{name: "could not judge", auditStatus: 2, want: 2},
		{name: "does not build", buildStatus: 1, want: 1, saved: "a build error on stderr\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, auditGo(tc.buildStatus, tc.auditStatus))
			output := filepath.Join(t.TempDir(), "out.txt")
			if got := to.gateSkips(context.Background(), "ce", "/r/log.json", output, ""); got != tc.want {
				t.Fatalf("gateSkips = %d, want %d", got, tc.want)
			}
			builtBinary(t, to)
			if tc.buildStatus != 0 {
				if len(to.runner.calls) != 1 {
					t.Fatalf("calls = %q, want the build alone", to.runner.lines())
				}
				saved, _ := os.ReadFile(output)
				if string(saved) != tc.saved {
					t.Fatalf("saved = %q, want %q", saved, tc.saved)
				}
			}
		})
	}
}

// TestGateSkips_GoThatCannotStart_FailsTheGate holds the gate to failing
// when go itself cannot be started, as on a root that is not there.
func TestGateSkips_GoThatCannotStart_FailsTheGate(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: -1, err: errStart} })
	if got := to.gateSkips(context.Background(), "ce", "/r/log.json", filepath.Join(t.TempDir(), "o.txt"), ""); got != 1 {
		t.Fatalf("gateSkips = %d, want 1", got)
	}
	if got := to.gateSkips(context.Background(), "ce", "/r/log.json", filepath.Join(t.TempDir(), "missing", "o.txt"), ""); got != 1 {
		t.Fatalf("gateSkips over an output it cannot open = %d, want 1", got)
	}
}

// TestGateRelease_Version_IsHandedOverAlone holds the release gate to passing
// the first word of the version line, whole for a prerelease and unknown for
// an instance that did not answer, to adding -complete for a complete run and
// for no other (issue 2144), and to answering with the command's status.
func TestGateRelease_Version_IsHandedOverAlone(t *testing.T) {
	cases := []struct {
		name, tested string
		complete     bool
		auditStatus  int
		want         string
	}{
		{name: "release", tested: "19.6.0-ee (revision abc123)", want: "-check-release -gitlab-version 19.6.0-ee"},
		{name: "prerelease", tested: "19.7.0-rc42.ee.0 (revision abc)", want: "-check-release -gitlab-version 19.7.0-rc42.ee.0"},
		{name: "unknown", tested: "unknown (GET http://x/api/v4/version did not answer)", auditStatus: 2, want: "-check-release -gitlab-version unknown"},
		{name: "newer", tested: "20.0.0 (revision x)", auditStatus: 1, want: "-check-release -gitlab-version 20.0.0"},
		{name: "complete run", tested: "19.7.0-ee (revision abc)", complete: true, want: "-check-release -gitlab-version 19.7.0-ee -complete"},
		{name: "complete run on an older release", tested: "19.6.2-ee (revision abc)", complete: true, auditStatus: 1, want: "-check-release -gitlab-version 19.6.2-ee -complete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, auditGo(0, tc.auditStatus))
			if got := to.gateRelease(context.Background(), tc.tested, tc.complete); got != tc.auditStatus {
				t.Fatalf("gateRelease = %d, want %d", got, tc.auditStatus)
			}
			builtBinary(t, to)
			if got := strings.Join(to.runner.calls[1].args, " "); got != tc.want {
				t.Fatalf("args = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStampCompleteRun_Pass_IsStampedPendingFromTheRoot holds the stamp to
// being written by cmd/merge_coverage from the root under its pending name,
// and a pass it cannot stamp to being left without one and said so.
func TestStampCompleteRun_Pass_IsStampedPendingFromTheRoot(t *testing.T) {
	reports := t.TempDir()
	stamp := filepath.Join(reports, "e2e-ce-coverprofile.complete")
	packages := "./test/e2e/internal/fixture,./test/e2e/modeleval"

	t.Run("stamped", func(t *testing.T) {
		to := newTestOrchestrator(t, func(c command) fakeAnswer {
			writeFile(t, c.args[len(c.args)-1], "the stamp\n")
			return fakeAnswer{}
		})
		if !to.stampCompleteRun(context.Background(), packages, stamp) {
			t.Fatal("a pass that was stamped is reported as not stamped")
		}
		c := to.runner.calls[0]
		want := "go run ./cmd/merge_coverage/ -packages " + packages + " -stamp " + stamp + pendingSuffix
		if commandLine(c) != want || c.dir != to.root {
			t.Fatalf("command = %q in %s, want %q in the root", commandLine(c), c.dir, want)
		}
		if _, err := os.Stat(stamp + pendingSuffix); err != nil {
			t.Fatalf("no pending stamp: %v", err)
		}
	})

	t.Run("cannot stamp", func(t *testing.T) {
		to := newTestOrchestrator(t, func(c command) fakeAnswer {
			writeFile(t, c.args[len(c.args)-1], "half a stamp")
			return fakeAnswer{stderr: "a stamp error on stderr\n", status: 1}
		})
		if to.stampCompleteRun(context.Background(), packages, stamp) {
			t.Fatal("a pass that could not be stamped is reported as stamped")
		}
		if _, err := os.Stat(stamp + pendingSuffix); !os.IsNotExist(err) {
			t.Fatal("a pass that could not be stamped left a pending stamp")
		}
		assertLines(t, to.errOut.String(), []string{"a stamp error on stderr", "make e2e-support-coverage-record will refuse its profile"}, []string{"could not be removed"})
	})

	t.Run("cannot stamp nor remove what it left", func(t *testing.T) {
		to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: 1} })
		held := filepath.Join(t.TempDir(), "stamp")
		holdPath(t, held+pendingSuffix)
		if to.stampCompleteRun(context.Background(), packages, held) {
			t.Fatal("a pass that could not be stamped is reported as stamped")
		}
		assertLines(t, to.errOut.String(), []string{"WARNING: the unfinished stamp could not be removed: "}, nil)
	})
}

// TestKeepCompleteRunStamps_Status_DecidesWhetherTheyStay holds the pending
// stamps to taking their own names only when the run ended with 0, and to
// being removed otherwise.
func TestKeepCompleteRunStamps_Status_DecidesWhetherTheyStay(t *testing.T) {
	main, final := "e2e-ce-coverprofile.complete", "e2e-ce-final-coverprofile.complete"
	cases := []struct {
		name    string
		status  int
		pending []string
		want    []string
	}{
		{name: "complete run keeps both", status: 0, pending: []string{main, final}, want: []string{main, final}},
		{name: "pass with no pending stamp gets none", status: 0, pending: []string{main}, want: []string{main}},
		{name: "failed run keeps none", status: 1, pending: []string{main, final}},
		{name: "unjudged run keeps none", status: 2, pending: []string{main, final}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reports := t.TempDir()
			for _, name := range tc.pending {
				writeFile(t, filepath.Join(reports, name+pendingSuffix), "the stamp of "+name+"\n")
			}
			to := newTestOrchestrator(t, nil)
			to.keepCompleteRunStamps(tc.status, filepath.Join(reports, main), filepath.Join(reports, final))
			if to.errOut.Len() != 0 {
				t.Fatalf("stderr = %q, want nothing", to.errOut)
			}
			entries, _ := os.ReadDir(reports)
			var held []string
			for _, entry := range entries {
				held = append(held, entry.Name())
			}
			if !slices.Equal(held, tc.want) {
				t.Fatalf("held = %q, want %q", held, tc.want)
			}
			for _, name := range tc.want {
				content, _ := os.ReadFile(filepath.Join(reports, name))
				if string(content) != "the stamp of "+name+"\n" {
					t.Fatalf("%s holds %q", name, content)
				}
			}
		})
	}
}

// TestKeepCompleteRunStamps_FileThatWillNotMove_IsSaid holds a stamp that
// could not be given its name, and one that could not be removed, to a
// warning: the one who records the coverage is refused the profile later, and
// this is where the reason is known.
func TestKeepCompleteRunStamps_FileThatWillNotMove_IsSaid(t *testing.T) {
	t.Run("not renamed", func(t *testing.T) {
		to := newTestOrchestrator(t, nil)
		stamp := filepath.Join(to.root, "stamp")
		writeFile(t, stamp+pendingSuffix, "the stamp\n")
		holdPath(t, stamp)
		to.keepCompleteRunStamps(0, stamp)
		assertLines(t, to.errOut.String(), []string{"WARNING: a complete run's stamp could not be given its name"}, nil)
	})
	t.Run("not removed", func(t *testing.T) {
		to := newTestOrchestrator(t, nil)
		stamp := filepath.Join(to.root, "stamp")
		holdPath(t, stamp+pendingSuffix)
		to.keepCompleteRunStamps(1, stamp)
		assertLines(t, to.errOut.String(), []string{"WARNING: the stamp of a run that was not complete could not be removed"}, nil)
	})
}
