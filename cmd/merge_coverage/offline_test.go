// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// offline_test.go covers what the command does before it reads a profile:
// the run profiles -online-dir takes, and the offline tests -run-offline
// runs, with the go command stood in for.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// TestRunProfiles_TakesEveryRunProfileAndNothingElse checks that the run
// profiles of a directory are its <stem>-coverprofile.out files in order,
// and that a directory with none, or none at all, is refused with what to
// run.
func TestRunProfiles_TakesEveryRunProfileAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	// sequential: setup steps building one directory, which runProfiles reads below
	for _, name := range []string{"ee-coverprofile.out", "ce-coverprofile.out", "e2e-support-offline.out", "ce-coverprofile.complete"} {
		writeProfile(t, dir, name, "mode: set\n")
	}
	if err := os.Mkdir(filepath.Join(dir, "x-coverprofile.out"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := runProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(dir, "ce-coverprofile.out"), filepath.Join(dir, "ee-coverprofile.out")}; !slices.Equal(got, want) {
		t.Errorf("runProfiles = %q, want %q", got, want)
	}
	for name, empty := range map[string]string{"no run profile": t.TempDir(), "no directory": filepath.Join(t.TempDir(), "absent")} {
		t.Run(name, func(t *testing.T) {
			if _, emptyErr := runProfiles(empty); emptyErr == nil || !strings.Contains(emptyErr.Error(), "run make test-e2e-ce or make test-e2e-ee first") {
				t.Errorf("runProfiles(%s) = %v, want the runs to make named", empty, emptyErr)
			}
		})
	}
}

// TestRunProfiles_ADirectoryThatCannotBeListed_IsItsOwnFailure checks that a
// directory the system refuses to list is reported with its reason, and not as
// one no run has written to, which would send the reader to run the suite.
func TestRunProfiles_ADirectoryThatCannotBeListed_IsItsOwnFailure(t *testing.T) {
	got, err := runProfiles("reports\x00")
	if !errors.Is(err, syscall.EINVAL) || strings.Contains(err.Error(), "test-e2e") {
		t.Errorf("runProfiles = %v, want the system's refusal and no run named", err)
	}
	if len(got) != 0 {
		t.Errorf("runProfiles = %q, want none", got)
	}
}

// goCall is one go command the stand-in was asked to run.
type goCall struct {
	args, env []string
}

// stubRunGo puts a stand-in for the go command in place for the test,
// recording each call and writing profile to the -coverprofile it names;
// fail makes it fail.
func stubRunGo(t *testing.T, profile string, fail bool) *[]goCall {
	t.Helper()
	previous := runGo
	t.Cleanup(func() { runGo = previous })
	calls := &[]goCall{}
	runGo = func(_ context.Context, env []string, _, _ io.Writer, args ...string) error {
		*calls = append(*calls, goCall{args: args, env: env})
		if fail {
			return errors.New("exit status 1")
		}
		for _, arg := range args {
			if out, ok := strings.CutPrefix(arg, "-coverprofile="); ok {
				return os.WriteFile(out, []byte(profile), 0o600)
			}
		}
		return nil
	}
	return calls
}

// TestRunOfflineTests_RunsThePackagesWithTheSwitchesEmptied checks the go
// command the offline half is: both packages tested with the e2e tag and
// measured together into the profile named, with the four variables that
// could make it a paid run or a sweep set empty however the caller's
// environment sets them.
func TestRunOfflineTests_RunsThePackagesWithTheSwitchesEmptied(t *testing.T) {
	t.Setenv("MODELEVAL_MODELS", "anthropic:a-model")
	t.Setenv("E2E_SWEEP_PREFIX", "proj-")
	calls := stubRunGo(t, "", false)
	pkgs := []string{fixturePkg, modelevalPkg}
	if err := runOfflineTests(t.Context(), pkgs, "offline.out", io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("the go command was run %d times, want once", len(*calls))
	}
	call := (*calls)[0]
	want := []string{"test", "-tags", "e2e", "-count=1", "-coverpkg=" + fixturePkg + "," + modelevalPkg, "-coverprofile=offline.out", fixturePkg, modelevalPkg}
	if !slices.Equal(call.args, want) {
		t.Errorf("go was run with %q, want %q", call.args, want)
	}
	for _, name := range offlineEmptied {
		var values []string
		for _, entry := range call.env {
			if value, ok := strings.CutPrefix(entry, name+"="); ok {
				values = append(values, value)
			}
		}
		if !slices.Equal(values, []string{""}) {
			t.Errorf("%s reached the tests as %q, want it set once and empty", name, values)
		}
	}
}

// TestRunMain_RunOfflineAndOnlineDir_MergeWhatTheyFind runs the command the
// report target runs, with the go command stood in for by one that writes
// the fixture's offline profile, over a report directory holding the
// fixture's run profile: the report is the fixture's.
func TestRunMain_RunOfflineAndOnlineDir_MergeWhatTheyFind(t *testing.T) {
	reports := t.TempDir()
	writeProfile(t, reports, "ce-coverprofile.out", onlineProfile)
	calls := stubRunGo(t, offlineProfile, false)
	args := []string{
		"-packages", "./test/e2e/internal/fixture,./test/e2e/modeleval",
		"-run-offline", "-offline", filepath.Join(reports, "e2e-support-offline.out"), "-online-dir", reports,
	}
	var stdout, stderr bytes.Buffer
	if code := runMain(args, &stdout, &stderr); code != 0 {
		t.Fatalf("runMain() = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if len(*calls) != 1 {
		t.Errorf("the offline tests were run %d times, want once", len(*calls))
	}
	if !strings.Contains(stdout.String(), "Runs: `ce-coverprofile.out`.") || !strings.Contains(stdout.String(), "| `test/e2e/internal/fixture` | 2/6 (33.3%) | 1/6 (16.6%) | 3/6 (50.0%) | 1 |") {
		t.Errorf("stdout =\n%s\nwant the report of the fixture package", stdout.String())
	}
}

// TestRunMain_RunOffline_ARunProfileNamedFirst_IsNotWrittenOver holds the
// offline tests to the profile -offline names, whatever order the command line
// names the two halves in: a run profile is never the file they write.
func TestRunMain_RunOffline_ARunProfileNamedFirst_IsNotWrittenOver(t *testing.T) {
	reports := t.TempDir()
	online := writeProfile(t, reports, "ce-coverprofile.out", onlineProfile)
	offline := filepath.Join(reports, "e2e-support-offline.out")
	calls := stubRunGo(t, offlineProfile, false)
	var stdout, stderr bytes.Buffer
	args := []string{"-packages", fixturePkg, "-online", online, "-run-offline", "-offline", offline}
	if code := runMain(args, &stdout, &stderr); code != 0 {
		t.Fatalf("runMain() = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if len(*calls) != 1 || !slices.Contains((*calls)[0].args, "-coverprofile="+offline) {
		t.Errorf("the go command was run as %+v, want once with -coverprofile=%s", *calls, offline)
	}
	if kept, err := os.ReadFile(online); err != nil || string(kept) != onlineProfile {
		t.Errorf("the run profile holds %q (%v), want it as the run left it", kept, err)
	}
}

// TestRunMain_RunOfflineAndOnlineDir_Refusals covers what stops the run
// before a profile is read: a report directory with no run profile, which
// is refused before the offline tests spend their time, and offline tests
// that fail.
func TestRunMain_RunOfflineAndOnlineDir_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name       string
		runProfile bool
		fail       bool
		want       string
		wantCalls  int
	}{
		{name: "no run profile", want: "no run profile under", wantCalls: 0},
		{name: "offline tests that fail", runProfile: true, fail: true, want: "the offline tests of", wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reports := t.TempDir()
			if tc.runProfile {
				writeProfile(t, reports, "ce-coverprofile.out", onlineProfile)
			}
			calls := stubRunGo(t, offlineProfile, tc.fail)
			args := []string{"-packages", "./test/e2e/internal/fixture", "-run-offline", "-offline", filepath.Join(reports, "offline.out"), "-online-dir", reports}
			var stdout, stderr bytes.Buffer
			if code := runMain(args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("runMain() = %d with %q on stderr, want 1 and %q", code, stderr.String(), tc.want)
			}
			if len(*calls) != tc.wantCalls {
				t.Errorf("the offline tests were run %d times, want %d", len(*calls), tc.wantCalls)
			}
		})
	}
}

// TestRunMain_RunOfflineAndOnlineDir_CommandLinesRefused covers the command
// lines the two flags cannot be part of.
func TestRunMain_RunOfflineAndOnlineDir_CommandLinesRefused(t *testing.T) {
	pkgs := []string{"-packages", "./test/e2e/internal/fixture"}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "two offline profiles to write", args: []string{"-run-offline", "-offline", "a", "-offline", "b", "-online", "c"}, want: "exactly one -offline"},
		{name: "a run directory beside the record", args: []string{"-offline", "a", "-online-dir", "d", "-check-record", "r"}, want: "takes no -online profile"},
		{name: "a run directory beside the stamp", args: []string{"-stamp", "s", "-online-dir", "d"}, want: "takes no -online-dir"},
		{name: "offline tests beside the stamp", args: []string{"-stamp", "s", "-run-offline"}, want: "takes no -run-offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runMain(append(slices.Clone(pkgs), tc.args...), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("runMain(%q) = %d with %q on stderr, want 2 and %q", tc.args, code, stderr.String(), tc.want)
			}
		})
	}
}

// TestRunGo_TheGoCommand_RunsWithTheEnvironmentGiven runs the real runGo on
// go version, which needs nothing else, and on a PATH with no go.
func TestRunGo_TheGoCommand_RunsWithTheEnvironmentGiven(t *testing.T) {
	var out bytes.Buffer
	if err := runGo(t.Context(), os.Environ(), &out, io.Discard, "version"); err != nil || !strings.HasPrefix(out.String(), "go version") {
		t.Errorf("runGo(version) = %v with %q, want the go command's version", err, out.String())
	}
	t.Setenv("PATH", t.TempDir())
	if err := runGo(t.Context(), nil, io.Discard, io.Discard, "version"); err == nil || !strings.Contains(err.Error(), "not on PATH") {
		t.Errorf("runGo with no go on PATH = %v, want it named as missing", err)
	}
}
