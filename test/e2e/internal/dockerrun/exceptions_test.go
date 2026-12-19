// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gitlabExceptions is two entries of GitLab's exceptions log as it writes
// them, one JSON object per line.
const gitlabExceptions = `{"severity":"ERROR","exception.class":"ActiveRecord::RecordNotFound"}` + "\n" +
	`{"severity":"ERROR","exception.class":"Gitlab::Git::CommandError"}` + "\n"

// exceptionsDocker answers the copy of the log, failing when fails is set.
func exceptionsDocker(fails bool) func(c command) fakeAnswer {
	return func(command) fakeAnswer {
		if fails {
			return fakeAnswer{stderr: "service \"gitlab\" is not running\n", status: 1}
		}
		return fakeAnswer{stdout: gitlabExceptions}
	}
}

// TestSaveGitLabExceptions_Log_IsSavedAsGitLabWroteIt holds the copy to the
// bytes the gitlab service holds, under the run's name, with no partial file
// left and the entries counted.
func TestSaveGitLabExceptions_Log_IsSavedAsGitLabWroteIt(t *testing.T) {
	to := newTestOrchestrator(t, exceptionsDocker(false))
	cfg := to.testConfig(t)
	destination := filepath.Join(t.TempDir(), "reports", "nested", "e2e-ce-gitlab-exceptions.json")
	to.saveGitLabExceptions(context.Background(), cfg, destination)
	saved, err := os.ReadFile(destination)
	if err != nil || string(saved) != gitlabExceptions {
		t.Fatalf("saved = (%q, %v), want the log", saved, err)
	}
	if _, statErr := os.Stat(destination + ".part"); !os.IsNotExist(statErr) {
		t.Fatal("the partial file was left")
	}
	if want := "    GitLab's exceptions log: 2 entries, saved to " + destination + "\n"; to.out.String() != want {
		t.Fatalf("stdout = %q, want %q", to.out.String(), want)
	}
	want := "docker " + strings.Join(cfg.compose, " ") + " exec -T gitlab cat " + exceptionsLog
	if lines := to.runner.lines(); len(lines) != 1 || lines[0] != want {
		t.Fatalf("calls = %q, want [%q]", lines, want)
	}
}

// TestSaveGitLabExceptions_Unreadable_WarnsAndLeavesNothing holds a log that
// cannot be read to a warning, no file under the run's name, an earlier
// run's file removed, and nothing that fails the run.
func TestSaveGitLabExceptions_Unreadable_WarnsAndLeavesNothing(t *testing.T) {
	to := newTestOrchestrator(t, exceptionsDocker(true))
	destination := filepath.Join(t.TempDir(), "e2e-ee-gitlab-exceptions.json")
	writeFile(t, destination, "an earlier run's log\n")
	to.saveGitLabExceptions(context.Background(), to.testConfig(t), destination)
	assertPaths(t, false, destination, destination+".part")
	if to.out.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing", to.out.String())
	}
	if want := "WARN: could not read GitLab's exceptions log from the gitlab service; none saved\n"; to.errOut.String() != want {
		t.Fatalf("stderr = %q, want %q", to.errOut.String(), want)
	}
}

// TestSaveGitLabExceptions_EarlierFileThatStays_IsNamed holds a file an
// earlier run left under this run's name, and that cannot be removed, to being
// named as not this run's: beside "none saved" alone it would be read as the
// log of the run that has just failed.
func TestSaveGitLabExceptions_EarlierFileThatStays_IsNamed(t *testing.T) {
	for name, fails := range map[string]bool{"log unreadable": true, "log read and not renamed over it": false} {
		t.Run(name, func(t *testing.T) {
			to := newTestOrchestrator(t, exceptionsDocker(fails))
			destination := filepath.Join(t.TempDir(), "e2e-ce-gitlab-exceptions.json")
			holdPath(t, destination)
			to.saveGitLabExceptions(context.Background(), to.testConfig(t), destination)
			assertPaths(t, false, destination+".part")
			assertLines(t, to.errOut.String(), []string{
				"WARN: could not read GitLab's exceptions log from the gitlab service; none saved\n",
				"WARN: " + destination + " is there and is not this run's exceptions log; it could not be removed: ",
			}, []string{destination + ".part"})
		})
	}
}

// TestSaveGitLabExceptions_PartThatCannotBeWritten_AsksNothing holds a log
// with nowhere to be copied to, to the warning before docker is asked.
func TestSaveGitLabExceptions_PartThatCannotBeWritten_AsksNothing(t *testing.T) {
	to := newTestOrchestrator(t, exceptionsDocker(false))
	destination := filepath.Join(t.TempDir(), "e2e-ce-gitlab-exceptions.json")
	holdPath(t, destination+".part")
	to.saveGitLabExceptions(context.Background(), to.testConfig(t), destination)
	if len(to.runner.calls) != 0 {
		t.Fatalf("calls = %q, want none", to.runner.lines())
	}
	assertLines(t, to.errOut.String(), []string{"none saved", destination + ".part is there"}, nil)
}

// TestSaveGitLabExceptions_DestinationThatCannotBeMade_AsksNothing holds a
// report directory that cannot be made to a warning before docker is asked.
func TestSaveGitLabExceptions_DestinationThatCannotBeMade_AsksNothing(t *testing.T) {
	to := newTestOrchestrator(t, exceptionsDocker(false))
	blocker := filepath.Join(t.TempDir(), "reports")
	writeFile(t, blocker, "a file where the directory would go\n")
	to.saveGitLabExceptions(context.Background(), to.testConfig(t), filepath.Join(blocker, "e2e-ce-gitlab-exceptions.json"))
	if len(to.runner.calls) != 0 {
		t.Fatalf("calls = %q, want none", to.runner.lines())
	}
	if !strings.Contains(to.errOut.String(), "none saved") {
		t.Fatalf("stderr = %q", to.errOut.String())
	}
}
