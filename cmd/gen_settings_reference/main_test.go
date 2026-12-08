// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
)

// TestRun_CommittedPages_AreWhatTheSettingsTableGenerates is the freshness
// gate: the four committed pages carry the tables and figures the settings
// table generates, so a row changed without make gen-settings-reference fails
// here and in make check-settings-reference.
func TestRun_CommittedPages_AreWhatTheSettingsTableGenerates(t *testing.T) {
	freshness.SkipIfDeferred(t)
	root, err := mcpsurface.ProjectRoot()
	if err != nil {
		t.Fatalf("finding the repository root: %v", err)
	}
	var out bytes.Buffer
	if err = run(root, sitePages(), true, &out); err != nil {
		t.Fatalf("the committed settings tables are stale; run make gen-settings-reference:\n%v", err)
	}
	// Each language carries the environment reference's regions and the
	// command-line reference's regions once, so the figure follows the
	// settings table's sections rather than a count written here.
	want := fmt.Sprintf("checked %d tables on 4 pages", (len(envRegions())+len(cliRegions()))*2)
	if !strings.Contains(out.String(), want) {
		t.Errorf("the check reported %q, want %q", out.String(), want)
	}
}

// stagePage writes content as the one page a test run generates, under a
// fresh root, and returns the root and the page.
func stagePage(t *testing.T, content string) (string, page) {
	t.Helper()
	root := t.TempDir()
	p := page{
		path:    "docs/page.mdx",
		lang:    english,
		regions: []region{{id: "only", render: func(language) string { return "| A | B |\n| - | - |\n| 1 | 2 |\n" }}},
	}
	path := filepath.Join(root, "docs", "page.mdx")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, p
}

// TestRun_WritesAndChecks_TheOwnedTable covers both modes on a staged page:
// the check refuses a stale table and leaves the page alone, the write
// replaces the table and nothing else, and the check passes afterwards.
func TestRun_WritesAndChecks_TheOwnedTable(t *testing.T) {
	stale := "intro\n\n" + markerComment("only") + "\n\n| A | B |\n| - | - |\n| 1 | old |\n\nafter\n"
	root, p := stagePage(t, stale)
	path := filepath.Join(root, "docs", "page.mdx")

	if err := run(root, []page{p}, true, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), regenerateHint) {
		t.Fatalf("the check of a stale page returned %v, want an error naming %q", err, regenerateHint)
	}
	if got, _ := os.ReadFile(path); string(got) != stale {
		t.Fatalf("the check rewrote the page:\n%s", got)
	}

	var out bytes.Buffer
	if err := run(root, []page{p}, false, &out); err != nil {
		t.Fatalf("writing the page: %v", err)
	}
	want := "intro\n\n" + markerComment("only") + "\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\nafter\n"
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Errorf("the page reads\n%s\nwant\n%s", got, want)
	}
	if out.String() != "gen_settings_reference: wrote 1 tables on 1 pages\n" {
		t.Errorf("the write reported %q", out.String())
	}
	if err := run(root, []page{p}, true, &bytes.Buffer{}); err != nil {
		t.Errorf("the check after a write failed: %v", err)
	}
}

// TestRun_MissingPage_IsAnError covers a page that is not on disk.
func TestRun_MissingPage_IsAnError(t *testing.T) {
	err := run(t.TempDir(), []page{{path: "nowhere.mdx", lang: english}}, true, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "read nowhere.mdx") {
		t.Errorf("run returned %v, want the read error naming the page", err)
	}
}

// TestRun_PageWithoutItsMarker_NamesThePage covers a page whose marker was
// removed: the run stops naming the page rather than skipping the table.
func TestRun_PageWithoutItsMarker_NamesThePage(t *testing.T) {
	root, p := stagePage(t, "| A | B |\n| - | - |\n")
	err := run(root, []page{p}, false, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "docs/page.mdx") || !strings.Contains(err.Error(), "no line is the marker of only") || !strings.Contains(err.Error(), markerComment("only")) {
		t.Errorf("run returned %v, want the missing marker named with its page", err)
	}
}

// TestRunMain_ExitCodes covers the exit code of each way the command ends.
func TestRunMain_ExitCodes(t *testing.T) {
	failingRoot := func() (string, error) { return "", errors.New("no root here") }
	for _, tc := range []struct {
		name   string
		args   []string
		root   func() (string, error)
		want   int
		stderr string
	}{
		{name: "help", args: []string{"-h"}, root: failingRoot, want: 0},
		{name: "unknown flag", args: []string{"-nope"}, root: failingRoot, want: 2, stderr: "-nope"},
		{name: "no root", args: []string{"-check"}, root: failingRoot, want: 1, stderr: "no root here"},
		{name: "no pages under the root", args: []string{"-check"}, root: func() (string, error) { return t.TempDir(), nil }, want: 1, stderr: "read site/src/content/docs/reference/environment.mdx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := runMain(tc.args, &stdout, &stderr, tc.root); got != tc.want {
				t.Errorf("runMain(%v) = %d, want %d; stderr: %s", tc.args, got, tc.want, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.stderr) {
				t.Errorf("stderr %q does not name %q", stderr.String(), tc.stderr)
			}
		})
	}
}

// TestRunMain_CommittedPages_ExitClean runs the check the way make
// check-settings-reference does, through runMain.
func TestRunMain_CommittedPages_ExitClean(t *testing.T) {
	freshness.SkipIfDeferred(t)
	var stdout, stderr bytes.Buffer
	if got := runMain([]string{"-check"}, &stdout, &stderr, mcpsurface.ProjectRoot); got != 0 {
		t.Errorf("runMain(-check) = %d; stderr: %s", got, stderr.String())
	}
}

// TestMain_HandsTheExitCodeToTheProcess covers main through the osExit seam.
func TestMain_HandsTheExitCodeToTheProcess(t *testing.T) {
	originalExit, originalArgs := osExit, os.Args
	t.Cleanup(func() { osExit, os.Args = originalExit, originalArgs })
	code := -1
	osExit = func(c int) { code = c }
	os.Args = []string{toolName, "-unknown-flag"}

	main()

	if code != 2 {
		t.Errorf("main exited with %d, want 2 for an unknown flag", code)
	}
}
