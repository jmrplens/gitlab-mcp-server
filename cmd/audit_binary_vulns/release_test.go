// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// release_test.go covers the version the release is judged at: VERSION read
// as the go command stamps it on a tagged build, the main module told apart
// in the scan, and the ranges of an advisory read the way govulncheck reads
// them.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadReleaseVersion_ReadsVERSIONAsTheTagStampsIt covers VERSION as this
// repository writes it, a bare version and a newline, read as the "v"-prefixed
// version the go command stamps on a build of the release tag, and the files
// that cannot be read as one.
func TestReadReleaseVersion_ReadsVERSIONAsTheTagStampsIt(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		content *string
		want    string
		wantErr string
	}{
		{name: "release", content: new("3.9.0\n"), want: "v3.9.0"},
		{name: "prerelease", content: new("3.10.0-rc.1"), want: "v3.10.0-rc.1"},
		{name: "absent", wantErr: "reading the release version"},
		{name: "not a version", content: new("three\n"), wantErr: `holds "three", which is not a semantic version`},
		{name: "prefixed twice", content: new("v3.9.0"), wantErr: "not a semantic version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			if tc.content != nil {
				if err := os.WriteFile(filepath.Join(dir, versionFile), []byte(*tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := readReleaseVersion(dir)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readReleaseVersion = %q, %v; want an error containing %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("readReleaseVersion = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestMainModule_IsTheModuleTheOnlyRootNames covers how the main module is
// told apart in the scan's module list, and the scans that name none.
func TestMainModule_IsTheModuleTheOnlyRootNames(t *testing.T) {
	t.Parallel()

	modules := []module{{Path: "stdlib", Version: "v1.27.5"}, ownModule, {Path: "example.com/dependency", Version: "v1.0.0"}}
	for _, tc := range []struct {
		name  string
		roots []string
		want  module
	}{
		{name: "one root", roots: []string{ownModule.Path}, want: ownModule},
		{name: "no root", roots: nil},
		{name: "two roots", roots: []string{ownModule.Path, "stdlib"}},
		{name: "a root no module carries", roots: []string{"example.com/absent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := mainModule(tc.roots, modules); got != tc.want {
				t.Errorf("mainModule(%v) = %+v, want %+v", tc.roots, got, tc.want)
			}
		})
	}
}

// TestAffects_ReadsTheRangesAsGovulncheckDoes covers the range semantics the
// judgement relies on: an introduction at "0", a fix, a range whose events are
// written out of order, a fix backported to an older line, a reintroduction,
// a second introduction before the fix, and the ranges that affect every
// version because they say nothing a version can fall outside of.
func TestAffects_ReadsTheRangesAsGovulncheckDoes(t *testing.T) {
	t.Parallel()

	backported := []osvRange{
		{Type: "SEMVER", Events: []osvEvent{{Introduced: "0"}, {Fixed: "3.4.2"}}},
		{Type: "SEMVER", Events: []osvEvent{{Introduced: "3.5.0"}, {Fixed: "3.6.0"}}},
	}
	reintroduced := []osvRange{{Type: "SEMVER", Events: []osvEvent{
		{Introduced: "0"}, {Fixed: "3.4.0"}, {Introduced: "3.8.0"}, {Fixed: "3.10.0"},
	}}}
	for _, tc := range []struct {
		name    string
		ranges  []osvRange
		version string
		want    bool
	}{
		{name: "pseudo-version below the fix", ranges: ownRanges("3.4.0"), version: ownModule.Version, want: true},
		{name: "release above the fix", ranges: ownRanges("3.4.0"), version: "v3.9.0", want: false},
		{name: "release at the fix", ranges: ownRanges("3.9.0"), version: "v3.9.0", want: false},
		{name: "release below the fix", ranges: ownRanges("3.10.0"), version: "v3.9.0", want: true},
		{name: "prefixed fix", ranges: ownRanges("v3.4.0"), version: "v3.9.0", want: false},
		{
			name:    "events out of order",
			ranges:  []osvRange{{Type: "SEMVER", Events: []osvEvent{{Fixed: "3.4.0"}, {Introduced: "3.1.0"}}}},
			version: "v3.2.0", want: true,
		},
		{
			name:    "before the introduction",
			ranges:  []osvRange{{Type: "SEMVER", Events: []osvEvent{{Fixed: "3.4.0"}, {Introduced: "3.1.0"}}}},
			version: "v3.0.5", want: false,
		},
		{
			name:    "introduction at 0 written last",
			ranges:  []osvRange{{Type: "SEMVER", Events: []osvEvent{{Fixed: "3.4.0"}, {Introduced: "0"}}}},
			version: "v3.9.0", want: false,
		},
		{name: "backport on the older line", ranges: backported, version: "v3.4.2", want: false},
		{name: "between the lines", ranges: backported, version: "v3.4.9", want: false},
		{name: "newer line before its fix", ranges: backported, version: "v3.5.1", want: true},
		{name: "reintroduced", ranges: reintroduced, version: "v3.9.0", want: true},
		{name: "fixed again", ranges: reintroduced, version: "v3.10.0", want: false},
		{
			name: "introduced again before the fix",
			ranges: []osvRange{{Type: "SEMVER", Events: []osvEvent{
				{Introduced: "0"}, {Introduced: "3.1.0"}, {Fixed: "3.4.0"},
			}}},
			version: "v3.2.0", want: true,
		},
		{name: "no ranges", ranges: nil, version: "v3.9.0", want: true},
		{name: "no SEMVER range", ranges: []osvRange{{Type: "GIT", Events: []osvEvent{{Fixed: "abc"}}}}, version: "v3.9.0", want: true},
		{name: "a range with no events", ranges: []osvRange{{Type: "SEMVER"}}, version: "v3.9.0", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := affects(tc.ranges, tc.version); got != tc.want {
				t.Errorf("affects(%+v, %s) = %v, want %v", tc.ranges, tc.version, got, tc.want)
			}
		})
	}
}

// TestEventBefore_OrdersByTheVersionNamed verifies the order the events of a
// range are read in: by the version each names, an introduction at "0" first,
// and two of those equal, so neither is before the other and the sort keeps
// them as the advisory wrote them.
func TestEventBefore_OrdersByTheVersionNamed(t *testing.T) {
	t.Parallel()

	zero := osvEvent{Introduced: "0"}
	for _, tc := range []struct {
		name string
		a, b osvEvent
		want bool
	}{
		{name: "the introduction at 0 before a fix", a: zero, b: osvEvent{Fixed: "0.0.1"}, want: true},
		{name: "a fix before the introduction at 0", a: osvEvent{Fixed: "0.0.1"}, b: zero},
		{name: "two introductions at 0", a: zero, b: zero},
		{name: "a fix before a later introduction", a: osvEvent{Fixed: "3.9.0"}, b: osvEvent{Introduced: "3.10.0"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := eventBefore(tc.a, tc.b); got != tc.want {
				t.Errorf("eventBefore(%+v, %+v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// TestRangesByModule_KeepsEveryEntryOfAModule covers an advisory listing the
// same module twice, whose ranges are both kept, beside another module's.
func TestRangesByModule_KeepsEveryEntryOfAModule(t *testing.T) {
	t.Parallel()

	entry := func(name, fixed string) osvAffected {
		var a osvAffected
		a.Package.Name = name
		a.Ranges = ownRanges(fixed)
		return a
	}
	got := rangesByModule([]osvAffected{entry(ownModule.Path, "3.4.0"), entry("example.com/other", "1.0.0"), entry(ownModule.Path, "3.6.0")})
	if len(got[ownModule.Path]) != 2 || len(got["example.com/other"]) != 1 {
		t.Errorf("rangesByModule = %+v, want two ranges for %s and one for the other module", got, ownModule.Path)
	}
}
