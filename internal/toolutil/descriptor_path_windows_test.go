// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package toolutil

import "testing"

// TestFinalPathName_WritesTheFormEvalSymlinksGives verifies the name
// GetFinalPathNameByHandle returns is written as filepath.EvalSymlinks writes
// the allowed directories it is compared with: a local path and a network
// path each lose the prefix the call adds, and a name without one is kept.
func TestFinalPathName_WritesTheFormEvalSymlinksGives(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "local path", raw: `\\?\C:\Users\me\AppData\Local\Temp\export.tar.gz`, want: `C:\Users\me\AppData\Local\Temp\export.tar.gz`},
		{name: "network path", raw: `\\?\UNC\server\share\export.tar.gz`, want: `\\server\share\export.tar.gz`},
		{name: "no prefix", raw: `C:\export.tar.gz`, want: `C:\export.tar.gz`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := finalPathName(tc.raw); got != tc.want {
				t.Errorf("finalPathName(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
