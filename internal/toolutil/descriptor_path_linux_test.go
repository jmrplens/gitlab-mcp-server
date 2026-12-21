// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

package toolutil

import "testing"

// TestRootNameStandsFor_AName_IsKeptOnlyWhenItIsTheRoots verifies that the
// name a descriptor of an allowed directory gives is kept as the root's only
// when it is the root's resolved path. Linux names a directory in one case
// only, so a name that differs, in case or by more, is the directory a link
// swapped in for the root reached, and it is dropped. The suite otherwise
// reaches this only with the root's own name, since no test swaps the root
// while it is opened.
func TestRootNameStandsFor_AName_IsKeptOnlyWhenItIsTheRoots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, named, root string
		wantKept          bool
	}{
		{name: "the root's own path", named: "/base/root", root: "/base/root", wantKept: true},
		{name: "case only", named: "/base/Root", root: "/base/root"},
		{name: "another directory", named: "/elsewhere/root", root: "/base/root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name, kept := rootNameStandsFor(nil, tc.named, tc.root)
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
