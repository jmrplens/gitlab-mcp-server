// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// main_test.go drives the command end to end: the release configuration read,
// every target built, every binary scanned against a database the test wrote,
// and the exit code the gate turns on.
package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// fixtureRelease writes a module and a GoReleaser configuration that builds
// it for the host, and returns the module directory and the configuration.
func fixtureRelease(t *testing.T) (dir, config string) {
	t.Helper()

	dir = writeFixtureModule(t)
	config = writeConfig(t, "builds:\n  - id: fixture\n    main: .\n    env: [CGO_ENABLED=0]\n    flags: [-trimpath]\n    goos: ["+
		hostTarget.goos+"]\n    goarch: ["+hostTarget.goarch+"]\n")
	return dir, config
}

// TestRunMain_AnUndeclaredAdvisoryFailsTheGate is the gate doing its job: a
// binary linking a module an advisory names fails the run, and the report
// says which advisory, which module and which target.
func TestRunMain_AnUndeclaredAdvisoryFailsTheGate(t *testing.T) {
	t.Parallel()

	dir, config := fixtureRelease(t)
	var stdout, stderr bytes.Buffer
	code := runMain(context.Background(), []string{"-dir", dir, "-config", config, "-db", writeVulnDB(t, everyStdlib, neverLinked)}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	want := "FINDING " + everyStdlib.id + " stdlib@"
	if !strings.Contains(stdout.String(), want) || !strings.Contains(stdout.String(), "in "+hostTarget.String()+": "+everyStdlib.summary) {
		t.Errorf("the report lacks the finding %q for %s:\n%s", want, hostTarget, stdout.String())
	}
	if strings.Contains(stdout.String(), neverLinked.id) {
		t.Errorf("the report names an advisory against a module the binary does not link:\n%s", stdout.String())
	}
}

// TestRun_ADeclaredAdvisoryPasses covers the other side: the same finding,
// accepted by a declaration, passes, and a database with nothing that applies
// passes with the clean verdict.
func TestRun_ADeclaredAdvisoryPasses(t *testing.T) {
	t.Parallel()

	dir, config := fixtureRelease(t)
	for _, tc := range []struct {
		name     string
		db       []fixtureAdvisory
		declared map[string]declaration
		want     string
	}{
		{
			name:     "declared",
			db:       []fixtureAdvisory{everyStdlib},
			declared: map[string]declaration{declarationKey(everyStdlib.id, "stdlib"): {category: categoryFixNotYetAdoptable, reason: "fixture"}},
			want:     "1 findings in the 1 binaries, each accepted by a declaration",
		},
		{
			name: "clean",
			db:   []fixtureAdvisory{neverLinked},
			want: "no advisory affects a module the 1 binaries link",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), auditConfig{dir: dir, config: config, db: writeVulnDB(t, tc.db...), declared: tc.declared}, &stdout, &stderr)
			if code != 0 || !strings.Contains(stdout.String(), tc.want) {
				t.Fatalf("exit %d, want 0 and %q\nstdout:\n%s\nstderr:\n%s", code, tc.want, stdout.String(), stderr.String())
			}
		})
	}
}

// untaggedCheckout commits the files of dir in a repository of their own with
// no tag, which is what CI checks out: the go command then stamps the main
// module of every binary built there with a pseudo-version below every
// release, v0.0.0-<time>-<commit> for this fixture. git runs isolated from the
// machine's and the user's configuration, under an identity of its own.
func untaggedCheckout(t *testing.T, dir string) {
	t.Helper()

	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "--all"},
		{"commit", "--quiet", "--no-gpg-sign", "--message", "fixture"},
	} {
		cmd := exec.CommandContext(context.Background(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL="+global, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// TestRun_TheMainModule_IsJudgedAtVERSION drives the case a published
// advisory against this project creates in CI: the binary is built from an
// untagged commit, its main module carries a pseudo-version every advisory
// against the module matches, and the release built from the same tree is
// tagged with VERSION.
//
// An advisory fixed at VERSION is cleared and the run passes; the same
// advisory fixed after VERSION fails it; and an advisory against the standard
// library, a module the binary links rather than builds, fails the run beside
// a cleared one, so judging the main module at VERSION excuses nothing else.
func TestRun_TheMainModule_IsJudgedAtVERSION(t *testing.T) {
	t.Parallel()

	dir, config := fixtureRelease(t)
	untaggedCheckout(t, dir)
	fixedAtVersion := fixtureAdvisory{id: "GO-2099-0011", module: fixtureModulePath, summary: "A fixture advisory fixed at VERSION", fixed: fixtureVersion}
	fixedAfter := fixtureAdvisory{id: "GO-2099-0012", module: fixtureModulePath, summary: "A fixture advisory fixed after VERSION", fixed: "1.3.0"}

	for _, tc := range []struct {
		name       string
		db         []fixtureAdvisory
		wantCode   int
		want, lack []string
	}{
		{
			name:     "fixed at VERSION",
			db:       []fixtureAdvisory{fixedAtVersion},
			wantCode: 0,
			want: []string{
				"cleared " + fixedAtVersion.id + " " + fixtureModulePath + "@v0.0.0-",
				"(fixed in v" + fixtureVersion + ") in " + hostTarget.String() + ": the module this tree builds, which its release stamps v" + fixtureVersion,
				"no advisory affects a module the 1 binaries link",
			},
			lack: []string{"FINDING"},
		},
		{
			name:     "fixed after VERSION",
			db:       []fixtureAdvisory{fixedAfter},
			wantCode: 1,
			want:     []string{"FINDING " + fixedAfter.id + " " + fixtureModulePath + "@v0.0.0-", "(fixed in v1.3.0)", fixedAfter.summary},
			lack:     []string{"cleared"},
		},
		{
			name:     "a dependency beside a cleared advisory",
			db:       []fixtureAdvisory{fixedAtVersion, everyStdlib},
			wantCode: 1,
			want:     []string{"cleared " + fixedAtVersion.id, "FINDING " + everyStdlib.id + " stdlib@", "FAILED: 1 undeclared findings"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), auditConfig{dir: dir, config: config, db: writeVulnDB(t, tc.db...)}, &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tc.wantCode, stdout.String(), stderr.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("the report lacks %q:\n%s", want, stdout.String())
				}
			}
			for _, lack := range tc.lack {
				if strings.Contains(stdout.String(), lack) {
					t.Errorf("the report carries %q:\n%s", lack, stdout.String())
				}
			}
		})
	}
}

// TestRun_ARunThatCannotBeMade_FailsOnStderr covers each step failing: the
// configuration, the build and the scan. A gate that could not check the
// release must not read as one that passed.
func TestRun_ARunThatCannotBeMade_FailsOnStderr(t *testing.T) {
	t.Parallel()

	dir, config := fixtureRelease(t)
	// A directory holding VERSION and no module, which builds nothing.
	noModule := t.TempDir()
	if err := os.WriteFile(filepath.Join(noModule, versionFile), []byte(fixtureVersion+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		cfg  auditConfig
		want string
	}{
		{name: "configuration", cfg: auditConfig{dir: dir, config: filepath.Join(dir, "absent.yml")}, want: "absent.yml"},
		{name: "release version", cfg: auditConfig{dir: t.TempDir(), config: config}, want: "reading the release version"},
		{name: "build", cfg: auditConfig{dir: noModule, config: config}, want: "building fixture"},
		{name: "scan", cfg: auditConfig{dir: dir, config: config, db: "file://" + filepath.ToSlash(filepath.Join(t.TempDir(), "absent"))}, want: "govulncheck on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), tc.cfg, &stdout, &stderr); code != 1 {
				t.Fatalf("exit %d, want 1", code)
			}
			if !strings.Contains(stderr.String(), tc.want) || stdout.Len() != 0 {
				t.Errorf("stderr %q lacks %q, or stdout carried a report: %q", stderr.String(), tc.want, stdout.String())
			}
		})
	}
}

// TestRun_NoDirectoryForTheBinaries_FailsOnStderr covers the temporary
// directory the binaries are built into not being creatable, which is set up
// by pointing every variable the platforms read it from at nothing.
func TestRun_NoDirectoryForTheBinaries_FailsOnStderr(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, absent)
	}

	dir, config := fixtureRelease(t)
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), auditConfig{dir: dir, config: config}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), absent) {
		t.Errorf("stderr %q does not name the directory it could not create in", stderr.String())
	}
}

// TestRunMain_ArgumentsItCannotRead covers the command line: -h is not an
// error, and an unknown flag or a positional argument is a usage error rather
// than a run.
func TestRunMain_ArgumentsItCannotRead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{name: "help", args: []string{"-h"}, want: 0},
		{name: "unknown flag", args: []string{"-nope"}, want: 2},
		{name: "positional argument", args: []string{"./cmd/server"}, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			if code := runMain(context.Background(), tc.args, &stdout, &stderr); code != tc.want {
				t.Errorf("runMain(%q) = %d, want %d", tc.args, code, tc.want)
			}
		})
	}
}

// TestMain_HandsTheExitCodeToTheProcess covers main itself through the exit
// seam, with a configuration that does not exist so it stops before building.
func TestMain_HandsTheExitCodeToTheProcess(t *testing.T) {
	previousArgs, previousExit := os.Args, exitProcess
	t.Cleanup(func() { os.Args, exitProcess = previousArgs, previousExit })

	os.Args = []string{toolName, "-config", filepath.Join(t.TempDir(), "absent.yml")}
	code := -1
	exitProcess = func(c int) { code = c }
	main()
	if code != 1 {
		t.Fatalf("main exited %d, want 1 for a configuration that does not exist", code)
	}
}
