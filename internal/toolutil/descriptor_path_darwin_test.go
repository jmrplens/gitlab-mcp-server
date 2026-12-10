// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build darwin

package toolutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestRootNameStandsFor_ADifferenceOfCase_IsKeptOnlyOnAVolumeThatIgnoresCase
// verifies the name a descriptor of an allowed directory gives is kept as the
// root's when it is the root's resolved path, and when it differs only in case
// on a volume that ignores case, which is what a root written in another case
// there gives. On a case-sensitive volume a name that differs only in case is
// another directory, which a root swapped for a link to it while it was named
// would leave as the root's name, so it is dropped, and so is a name the volume
// cannot say anything about and one that differs by more than case.
func TestRootNameStandsFor_ADifferenceOfCase_IsKeptOnlyOnAVolumeThatIgnoresCase(t *testing.T) {
	d, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	errCannotSay := errors.New("the volume cannot say whether it ignores case")
	const ignoresCase, caseSensitive = 0, 1
	cases := []struct {
		name, named, root string
		sensitivity       int
		probeErr          error
		wantKept          bool
	}{
		{name: "the root's own path", named: "/base/root", root: "/base/root", sensitivity: caseSensitive, wantKept: true},
		{name: "case only, on a volume that ignores case", named: "/base/Root", root: "/base/root", sensitivity: ignoresCase, wantKept: true},
		{name: "case only, on a case-sensitive volume", named: "/base/ROOT", root: "/base/root", sensitivity: caseSensitive},
		{name: "case only, on a volume that cannot say", named: "/base/Root", root: "/base/root", sensitivity: ignoresCase, probeErr: errCannotSay},
		{name: "another directory", named: "/elsewhere/root", root: "/base/root", sensitivity: ignoresCase},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replaceForTest(t, &caseSensitivity, func(int) (int, error) { return tc.sensitivity, tc.probeErr })
			name, kept := rootNameStandsFor(d, tc.named, tc.root)
			if kept != tc.wantKept {
				t.Fatalf("rootNameStandsFor(%q, %q) kept = %v, want %v", tc.named, tc.root, kept, tc.wantKept)
			}
			if kept && name != tc.named {
				t.Errorf("rootNameStandsFor(%q, %q) = %q, want the descriptor's name", tc.named, tc.root, name)
			}
			if !kept && name != "" {
				t.Errorf("rootNameStandsFor(%q, %q) = %q, want nothing named", tc.named, tc.root, name)
			}
		})
	}
}

// TestVolumeIgnoresCase_ADirectory_AgreesWithALookupInAnotherCase verifies
// fpathconf(_PC_CASE_SENSITIVE) answers for the volume a temporary directory
// is on, and that its answer is the one a lookup of the directory written in
// another case gives there.
func TestVolumeIgnoresCase_ADirectory_AgreesWithALookupInAnotherCase(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "probe")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ignores, err := volumeIgnoresCase(d)
	if err != nil {
		t.Fatalf("volumeIgnoresCase(%s) error = %v", dir, err)
	}
	_, statErr := os.Stat(filepath.Join(base, "PROBE"))
	if found := statErr == nil; ignores != found {
		t.Errorf("volumeIgnoresCase(%s) = %v, while a lookup in another case found the directory: %v", dir, ignores, found)
	}
}

// TestVolumeIgnoresCase_AClosedDescriptor_ReturnsError verifies a descriptor
// fpathconf cannot ask is answered with an error, which [rootNameStandsFor]
// takes as a volume that cannot say.
func TestVolumeIgnoresCase_AClosedDescriptor_ReturnsError(t *testing.T) {
	d, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = volumeIgnoresCase(d); err == nil {
		t.Error("volumeIgnoresCase(closed descriptor) error = nil, want one")
	}
}
