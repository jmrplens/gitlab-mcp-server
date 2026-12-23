// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// main_test.go covers the command line: which subcommand a run makes, the
// usage errors refused before any starts, the manifest subcommand's own
// failures, and the exit code main hands the process.
package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRunIn_RunsTheSubcommandItIsNamed covers the first argument and the
// number of arguments each subcommand takes: each is reached by its name,
// help is not an error, and anything else is refused with exit 2 and the
// usage.
func TestRunIn_RunsTheSubcommandItIsNamed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		args   []string
		want   int
		stdout string
		stderr string
	}{
		{name: "no subcommand", args: nil, want: 2, stderr: "usage: release_packages mcpb VERSION"},
		{name: "an unknown subcommand", args: []string{"pack"}, want: 2, stderr: `release_packages: unknown subcommand "pack"`},
		{name: "-h", args: []string{"-h"}, want: 0, stdout: "usage: release_packages mcpb VERSION"},
		{name: "-help", args: []string{"-help"}, want: 0, stdout: "release_packages server-json-packages"},
		{name: "--help", args: []string{"--help"}, want: 0, stdout: "release_packages mcpb-manifest PLATFORM"},
		{name: "help", args: []string{"help"}, want: 0, stdout: "release_packages mcpb-manifest PLATFORM"},
		{name: "mcpb without a version", args: []string{"mcpb"}, want: 2, stderr: "release_packages: mcpb takes other arguments"},
		{name: "mcpb with three arguments", args: []string{"mcpb", "1", "dist", "x"}, want: 2, stderr: "release_packages: mcpb takes other arguments"},
		{name: "mcpb over an empty tree", args: []string{"mcpb", "1.0.0"}, want: 1, stderr: "ERROR: mcpb/manifest.json not found (run from the repository root)"},
		{name: "mcpb into another dist", args: []string{"mcpb", "1.0.0", "out"}, want: 1, stderr: "ERROR: mcpb/manifest.json not found"},
		{name: "mcpb-manifest without a platform", args: []string{"mcpb-manifest"}, want: 2, stderr: "mcpb-manifest takes other arguments"},
		{name: "mcpb-manifest with three arguments", args: []string{"mcpb-manifest", "linux", "a", "b"}, want: 2, stderr: "mcpb-manifest takes other arguments"},
		{name: "mcpb-manifest over an empty tree", args: []string{"mcpb-manifest", "linux"}, want: 1, stderr: "release_packages: mcpb/manifest.json could not be read as JSON"},
		{name: "mcpb-manifests without a directory", args: []string{"mcpb-manifests"}, want: 2, stderr: "mcpb-manifests takes other arguments"},
		{name: "mcpb-manifests with two directories", args: []string{"mcpb-manifests", "a", "b"}, want: 2, stderr: "mcpb-manifests takes other arguments"},
		{name: "mcpb-manifests over an empty tree", args: []string{"mcpb-manifests", "out"}, want: 1, stderr: "icon.png"},
		{name: "server-json-packages with two arguments", args: []string{"server-json-packages", "a", "b"}, want: 2, stderr: "server-json-packages takes other arguments"},
		{name: "server-json-packages over an empty tree", args: []string{"server-json-packages"}, want: 1, stderr: "ERROR: server.json not found"},
		{name: "server-json-packages of another file", args: []string{"server-json-packages", "other.json"}, want: 1, stderr: "ERROR: other.json not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := runIn(t.TempDir(), tc.args, &stdout, &stderr, noEnv)
			if code != tc.want {
				t.Errorf("runIn(%q) = %d, want %d (stderr %q)", tc.args, code, tc.want, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.stdout) || !strings.Contains(stderr.String(), tc.stderr) {
				t.Errorf("runIn(%q) wrote %q on stdout and %q on stderr, want %q and %q", tc.args, stdout.String(), stderr.String(), tc.stdout, tc.stderr)
			}
			if tc.stdout == "" && stdout.Len() != 0 {
				t.Errorf("runIn(%q) wrote %q on stdout, want nothing", tc.args, stdout.String())
			}
		})
	}
}

// brokenWriter fails every write.
type brokenWriter struct{}

// Write fails.
func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("stdout is closed") }

// TestPrintPlatformManifest_ReadsAPathAndReportsAFailedWrite covers the
// manifest subcommand on an absolute path, on a manifest that is not JSON,
// and on a stdout it cannot write to.
func TestPrintPlatformManifest_ReadsAPathAndReportsAFailedWrite(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good := filepath.Join(dir, "manifest.json")
	writeFile(t, dir, "manifest.json", []byte(`{"server":{"mcp_config":{"command":"${__dirname}/s"}}}`))
	writeFile(t, dir, "bad.json", []byte(`{`))
	for _, tc := range []struct {
		name   string
		path   string
		stdout io.Writer
		want   int
		stderr string
	}{
		{name: "an absolute path", path: good, stdout: &bytes.Buffer{}, want: 0},
		{name: "a manifest that is not JSON", path: filepath.Join(dir, "bad.json"), stdout: &bytes.Buffer{}, want: 1, stderr: "bad.json could not be read as JSON: "},
		{name: "a stdout that refuses", path: good, stdout: brokenWriter{}, want: 1, stderr: "release_packages: stdout is closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			if code := printPlatformManifest("/nowhere", "darwin", tc.path, tc.stdout, &stderr); code != tc.want || !strings.Contains(stderr.String(), tc.stderr) {
				t.Errorf("exit %d and stderr %q, want %d and %q", code, stderr.String(), tc.want, tc.stderr)
			}
		})
	}
}

// TestMain_HandsTheExitCodeToTheProcess covers main and runMain: the code
// the subcommand decides, from the working directory, is the one the process
// exits with. It replaces os.Args and the exit seam, so it does not run in
// parallel.
func TestMain_HandsTheExitCodeToTheProcess(t *testing.T) {
	previousArgs, previousExit := os.Args, exitProcess
	t.Cleanup(func() { os.Args, exitProcess = previousArgs, previousExit })

	code := -1
	exitProcess = func(c int) { code = c }
	os.Args = []string{toolName, "mcpb-manifest", "freebsd", filepath.Join("..", "..", "mcpb", "manifest.json")}
	main()
	if code != 1 {
		t.Errorf("main exited %d for a platform Claude Desktop does not report, want 1", code)
	}
	os.Args = []string{toolName}
	main()
	if code != 2 {
		t.Errorf("main exited %d with no subcommand, want 2", code)
	}
}

// TestWritePlatformManifests_WhatItCannotReadOrWrite_IsReported covers a
// committed manifest that is not JSON, which writes no directory, and a
// platform directory whose name a file holds, which ends the run on that
// platform with the file kept.
func TestWritePlatformManifests_WhatItCannotReadOrWrite_IsReported(t *testing.T) {
	t.Parallel()

	committed, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(manifestPath)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, manifest, want string
		left                 []string
	}{
		{name: "a manifest that is not JSON", manifest: "{", want: manifestPath + " could not be read as JSON: ", left: []string{"out/linux"}},
		{name: "a file where a directory goes", manifest: string(committed), want: "linux", left: []string{"out/darwin/icon.png", "out/darwin/manifest.json", "out/linux", "out/win32/icon.png", "out/win32/manifest.json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeFile(t, root, manifestPath, []byte(tc.manifest))
			writeFile(t, root, iconPath, []byte("icon"))
			writeFile(t, root, "out/linux", []byte("kept"))
			var stdout, stderr bytes.Buffer
			code := runIn(root, []string{"mcpb-manifests", "out"}, &stdout, &stderr, noEnv)
			if code != 1 || !strings.HasPrefix(stderr.String(), toolName+": ") || !strings.Contains(stderr.String(), tc.want) || strings.Contains(stdout.String(), "linux manifest: ") {
				t.Errorf("exit %d, stdout %q, stderr %q; want 1, no linux manifest said and an error naming %q", code, stdout.String(), stderr.String(), tc.want)
			}
			after := snapshotTree(t, filepath.Join(root, "out"))
			var left []string
			for file := range after {
				left = append(left, "out/"+file)
			}
			slices.Sort(left)
			if !slices.Equal(left, tc.left) || string(after["linux"].data) != "kept" {
				t.Errorf("the run left %q with out/linux holding %q, want %q and the file kept", left, after["linux"].data, tc.left)
			}
		})
	}
}

// TestWritePlatformManifests_TheCommittedManifest_IsWrittenPerPlatform runs
// mcpb-manifests over the repository's own mcpb/: each platform's directory
// holds what mcpb-manifest prints for it and the committed icon, and what the
// directory held before is gone.
func TestWritePlatformManifests_TheCommittedManifest_IsWrittenPerPlatform(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	out := t.TempDir()
	beside := filepath.Join(out, "beside.json")
	stale := filepath.Join(out, "linux", "manifest.json")
	if err := os.MkdirAll(filepath.Dir(stale), 0o750); err != nil {
		t.Fatal(err)
	}
	// sequential: setup steps building one directory, which the run below writes into
	for _, path := range []string{beside, stale} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := runIn(root, []string{"mcpb-manifests", out}, &stdout, &stderr, noEnv); code != 0 {
		t.Fatalf("mcpb-manifests = %d, want 0; stderr %q", code, stderr.String())
	}
	icon, err := os.ReadFile(filepath.Join(root, iconPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range desktopPlatforms {
		var want bytes.Buffer
		if code := runIn(root, []string{"mcpb-manifest", platform}, &want, io.Discard, noEnv); code != 0 {
			t.Fatalf("mcpb-manifest %s = %d", platform, code)
		}
		if got, readErr := os.ReadFile(filepath.Join(out, platform, "manifest.json")); readErr != nil || !bytes.Equal(got, want.Bytes()) {
			t.Errorf("%s/manifest.json differs from what mcpb-manifest prints (%v)", platform, readErr)
		}
		if got, readErr := os.ReadFile(filepath.Join(out, platform, "icon.png")); readErr != nil || !bytes.Equal(got, icon) {
			t.Errorf("%s/icon.png is not the committed icon (%v)", platform, readErr)
		}
		if !strings.Contains(stdout.String(), platform+" manifest: ") {
			t.Errorf("stdout %q does not name the %s manifest", stdout.String(), platform)
		}
	}
	if got, readErr := os.ReadFile(beside); readErr != nil || string(got) != "{}" {
		t.Errorf("a file beside the platform directories was touched: %q (%v)", got, readErr)
	}
}
