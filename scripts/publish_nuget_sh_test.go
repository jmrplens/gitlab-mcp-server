// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// publish_nuget_sh_test.go tests scripts/publish-nuget.sh against a
// stand-in dotnet.
//
// The script stays a shell wrapper around `dotnet nuget push` now that
// cmd/release_packages packs and validates the packages. The cases run it
// with --no-assemble over a directory of the seven package files named as
// the nuget subcommand names them, with a stand-in dotnet first on PATH that
// records every call: the runtime packages are pushed before the pointer,
// with the key alone.

package scripts

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nugetVersion is the release every case pushes.
const nugetVersion = "9.8.7"

// nugetRIDs are the runtime packages, in the order the script pushes them.
var nugetRIDs = []string{"linux-x64", "linux-arm64", "osx-x64", "osx-arm64", "win-x64", "win-arm64"}

// publishNugetTree is one scratch tree of packages and a stand-in dotnet.
type publishNugetTree struct {
	work, out, bin, log string
}

// newPublishNugetTree writes the seven packages and the stand-in.
func newPublishNugetTree(t *testing.T) *publishNugetTree {
	t.Helper()
	requireTool(t, "bash")
	work := t.TempDir()
	tree := &publishNugetTree{
		work: work,
		out:  filepath.Join(work, "out"),
		bin:  filepath.Join(work, "bin"),
		log:  filepath.Join(work, "dotnet.log"),
	}
	writeFile(t, filepath.Join(tree.bin, "dotnet"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+shellQuote(tree.log)+"\n", 0o755)
	tree.pack(t)
	return tree
}

// pkg returns the path of the pointer package, or of one runtime's.
func (p *publishNugetTree) pkg(rid string) string {
	if rid == "" {
		return filepath.Join(p.out, "gitlab-mcp-server."+nugetVersion+".nupkg")
	}
	return filepath.Join(p.out, "gitlab-mcp-server."+rid+"."+nugetVersion+".nupkg")
}

// pack writes every package afresh.
func (p *publishNugetTree) pack(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(p.out); err != nil {
		t.Fatalf("clearing %s: %v", p.out, err)
	}
	for _, rid := range append(slices.Clone(nugetRIDs), "") {
		writeFile(t, p.pkg(rid), "a package", 0o644)
	}
}

// run runs the script with flags, with key as NUGET_API_KEY when it is not
// empty.
func (p *publishNugetTree) run(t *testing.T, key string, flags ...string) result {
	t.Helper()
	set := map[string]string{"PATH": p.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "NUGET_OUT": p.out}
	if key != "" {
		set["NUGET_API_KEY"] = key
	}
	env := environ(set, func(name string) bool {
		return (name == "NUGET_API_KEY" && key == "") || name == "RELEASE_PACKAGES"
	})
	argv := append([]string{"bash", rootPath(t, "scripts", "publish-nuget.sh"), filepath.Join(p.work, "dist"), nugetVersion}, flags...)
	return run(t, invocation{argv: argv, env: env, dir: rootPath(t)})
}

// pushes returns the argument lists of the push calls the stand-in recorded.
func (p *publishNugetTree) pushes(t *testing.T) [][]string {
	t.Helper()
	var out [][]string
	for line := range strings.SplitSeq(readFile(t, p.log), "\n") {
		if strings.HasPrefix(line, "nuget push") {
			out = append(out, strings.Fields(line))
		}
	}
	return out
}

// TestPublishNuget_Key_PushesRuntimePackagesBeforeThePointer verifies the
// push order and that every push carries --skip-duplicate, the key and
// nuget.org's feed.
func TestPublishNuget_Key_PushesRuntimePackagesBeforeThePointer(t *testing.T) {
	tree := newPublishNugetTree(t)
	res := tree.run(t, "secret-key", "--no-assemble")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	var pushed []string
	for _, args := range tree.pushes(t) {
		pushed = append(pushed, filepath.Base(args[2]))
	}
	var want []string
	for _, rid := range nugetRIDs {
		want = append(want, "gitlab-mcp-server."+rid+"."+nugetVersion+".nupkg")
	}
	want = append(want, "gitlab-mcp-server."+nugetVersion+".nupkg")
	if !slices.Equal(pushed, want) {
		t.Errorf("pushed %q, want %q", pushed, want)
	}
	for _, args := range tree.pushes(t) {
		t.Run(filepath.Base(args[2]), func(t *testing.T) {
			for _, arg := range []string{"--skip-duplicate", "secret-key", "https://api.nuget.org/v3/index.json"} {
				if !slices.Contains(args, arg) {
					t.Errorf("the push carries no %s: %q", arg, args)
				}
			}
		})
	}
}

// TestPublishNuget_DryRun_PushesNothingAndNeedsNoKey verifies a rehearsal.
func TestPublishNuget_DryRun_PushesNothingAndNeedsNoKey(t *testing.T) {
	tree := newPublishNugetTree(t)
	res := tree.run(t, "", "--no-assemble", "--dry-run")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	if got := tree.pushes(t); len(got) != 0 {
		t.Errorf("a dry run pushed %q", got)
	}
	if !strings.Contains(res.stdout, "nothing pushed") {
		t.Errorf("stdout does not say nothing was pushed: %s", res.stdout)
	}
}

// TestPublishNuget_Refusal_PushesNothing verifies the refusals before any
// push: no key, no tool to assemble with, and a tree that is not this
// release's.
func TestPublishNuget_Refusal_PushesNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		flags  []string
		tamper func(t *testing.T, tree *publishNugetTree)
		code   int
		said   string
	}{
		{name: "without a key", flags: []string{"--no-assemble"}, said: "NUGET_API_KEY"},
		{name: "assembling without the release_packages tool", flags: []string{"--dry-run"}, code: 1, said: "set RELEASE_PACKAGES to a build of cmd/release_packages"},
		{
			name: "a package is missing", flags: []string{"--no-assemble", "--dry-run"}, said: "is missing",
			tamper: func(t *testing.T, tree *publishNugetTree) {
				t.Helper()
				if err := os.Remove(tree.pkg("win-x64")); err != nil {
					t.Fatalf("removing a package: %v", err)
				}
			},
		},
		{
			name: "another version sits beside the release", flags: []string{"--no-assemble", "--dry-run"}, said: "not version",
			tamper: func(t *testing.T, tree *publishNugetTree) {
				t.Helper()
				copyFile(t, tree.pkg(""), filepath.Join(tree.out, "gitlab-mcp-server.0.0.1.nupkg"), 0o644)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPublishNugetTree(t)
			if tc.tamper != nil {
				tc.tamper(t, tree)
			}
			res := tree.run(t, "", tc.flags...)
			if tc.code != 0 && res.code != tc.code {
				t.Errorf("exit %d, want %d: %s", res.code, tc.code, res.output())
			}
			if res.code == 0 {
				t.Errorf("exit 0: %s", res.output())
			}
			if !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
			if got := tree.pushes(t); len(got) != 0 {
				t.Errorf("pushed %q", got)
			}
		})
	}
}
