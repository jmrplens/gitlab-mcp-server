// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// publish_npm_sh_test.go tests scripts/publish-npm.sh against a stand-in
// npm.
//
// The script publishes the six platform packages and then the launcher that
// pins them. Without a dist-tag npm moves `latest` to whatever it publishes,
// so a backport released after a newer version rolled every `npm install`
// back to it (issue 1323). The release workflow hands the script the
// dist-tag the order check of cmd/release_checks decides, and these cases
// hold the script to passing it to every publish, the launcher's included,
// and to publishing under npm's default when it is given none.
//
// They run a copy of the script in a scratch tree holding the seven
// package.json files --no-assemble expects, with a stand-in for npm first on
// PATH that records every call and answers `npm view` as for a version the
// registry does not hold yet. node reads the package names, as the script
// does.

package scripts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// npmVersion is the release every case publishes.
const npmVersion = "9.8.7"

// npmPlatformKeys are the six platform packages, in the order the script
// publishes them.
var npmPlatformKeys = []string{"linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64", "win32-x64", "win32-arm64"}

// npmStandin records every call and answers `npm view` as npm does for a
// version the registry does not hold.
const npmStandin = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$NPM_CALLS"
case "$1" in
  view) exit 1 ;;
  *) exit 0 ;;
esac
`

// publishNpmTree is one scratch tree with a copy of the script.
type publishNpmTree struct {
	work  string
	calls string
	env   []string
}

// newPublishNpmTree lays out the tree the script publishes from with
// --no-assemble.
func newPublishNpmTree(t *testing.T) *publishNpmTree {
	t.Helper()
	requireTool(t, "bash")
	requireTool(t, "node")
	work := t.TempDir()
	copyFile(t, rootPath(t, "scripts", "publish-npm.sh"), filepath.Join(work, "scripts", "publish-npm.sh"), 0o755)
	writePackage := func(relative, name string) {
		data, err := json.Marshal(map[string]string{"name": name, "version": npmVersion})
		if err != nil {
			t.Fatalf("encoding package.json: %v", err)
		}
		writeFile(t, filepath.Join(work, relative, "package.json"), string(data), 0o644)
	}
	for _, key := range npmPlatformKeys {
		writePackage(filepath.Join("npm", "packages", key), "@jmrp.io/gitlab-mcp-server-"+key)
	}
	writePackage(filepath.Join("npm", "gitlab-mcp-server"), "@jmrp.io/gitlab-mcp-server")
	bin := filepath.Join(work, "bin")
	writeFile(t, filepath.Join(bin, "npm"), npmStandin, 0o755)
	calls := filepath.Join(work, "npm-calls.txt")
	return &publishNpmTree{
		work:  work,
		calls: calls,
		env:   environ(map[string]string{"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"), "NPM_CALLS": calls}, nil),
	}
}

// run runs the copy of the script with --no-assemble and args.
func (p *publishNpmTree) run(t *testing.T, args ...string) result {
	t.Helper()
	argv := append([]string{"bash", filepath.Join(p.work, "scripts", "publish-npm.sh"), "dist", npmVersion, "--no-assemble"}, args...)
	return run(t, invocation{argv: argv, env: p.env})
}

// publishes returns the publish calls the stand-in recorded.
func (p *publishNpmTree) publishes(t *testing.T) []string {
	t.Helper()
	var out []string
	for line := range strings.SplitSeq(readFile(t, p.calls), "\n") {
		if strings.HasPrefix(line, "publish ") {
			out = append(out, line)
		}
	}
	return out
}

// expected returns the publish calls of every package, the launcher last,
// each ending in suffix.
func (p *publishNpmTree) expected(suffix string) []string {
	var out []string
	for _, key := range npmPlatformKeys {
		out = append(out, "publish "+filepath.Join(p.work, "npm", "packages", key)+" --access public"+suffix)
	}
	return append(out, "publish "+filepath.Join(p.work, "npm", "gitlab-mcp-server")+" --access public"+suffix)
}

// TestPublishNpm_DistTag_ReachesEveryPublish verifies that every package
// publishes under npm's default without a dist-tag and under the dist-tag
// given otherwise, the launcher last, on a dry run too.
func TestPublishNpm_DistTag_ReachesEveryPublish(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		suffix string
		said   string
	}{
		{name: "without a dist-tag every package publishes under npm's default"},
		{name: "a dist-tag reaches every publish, the launcher last", args: []string{"--tag", "release-3.1"}, suffix: " --tag release-3.1", said: "under the dist-tag release-3.1"},
		{name: "a dist-tag reaches a dry run too", args: []string{"--dry-run", "--tag", "release-3.1"}, suffix: " --dry-run --tag release-3.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPublishNpmTree(t)
			res := tree.run(t, tc.args...)
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.output())
			}
			if got, want := tree.publishes(t), tree.expected(tc.suffix); !slices.Equal(got, want) {
				t.Errorf("publishes = %q, want %q", got, want)
			}
			if !strings.Contains(res.stdout, tc.said) {
				t.Errorf("stdout does not say %q: %s", tc.said, res.stdout)
			}
		})
	}
}

// TestPublishNpm_BadOption_IsRefusedBeforeAnythingPublishes verifies that a
// dist-tag with no name and an unknown option stop the script with status 2
// before any publish.
func TestPublishNpm_BadOption_IsRefusedBeforeAnythingPublishes(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		said string
	}{
		{name: "--tag alone", args: []string{"--tag"}, said: "--tag needs the name of a dist-tag"},
		{name: "--tag with an empty name", args: []string{"--tag", ""}, said: "--tag needs the name of a dist-tag"},
		{name: "--tag followed by an option", args: []string{"--tag", "--dry-run"}, said: "--tag needs the name of a dist-tag"},
		{name: "an unknown option", args: []string{"--latest"}, said: "unknown option: --latest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPublishNpmTree(t)
			res := tree.run(t, tc.args...)
			if res.code != 2 {
				t.Errorf("exit %d, want 2: %s", res.code, res.output())
			}
			if !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
			if got := tree.publishes(t); len(got) != 0 {
				t.Errorf("published %q", got)
			}
		})
	}
}
