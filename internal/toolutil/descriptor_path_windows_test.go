// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package toolutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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

// TestOpenAndValidateFile_FromASubstDrive_IsAccepted verifies an upload and
// an import archive read from a subst drive whose allowed root is on that
// drive are accepted. GetFinalPathNameByHandle names the file on the drive the
// letter stands for, while filepath.EvalSymlinks keeps the letter, so the
// descriptor's name lies outside the root as its path resolves; the root is
// held under the name a descriptor of it gives as well, which is the same
// drive the file's descriptor names. A mapped network drive differs from its
// letter the same way, and needs a share no CI runner has.
func TestOpenAndValidateFile_FromASubstDrive_IsAccepted(t *testing.T) {
	drive := substDrive(t, t.TempDir())
	allowed := filepath.Join(drive+`\`, "allowed")
	if err := os.Mkdir(allowed, 0o700); err != nil {
		t.Fatal(err)
	}
	pointTempDirAt(t, allowed)
	t.Setenv(UploadDirAllowlistEnv, "")
	t.Setenv(ImportArchiveAllowlistEnv, "")

	cases := []struct {
		name string
		leaf string
		open func(path string) (*os.File, error)
	}{
		{
			name: "an upload",
			leaf: "upload.bin",
			open: func(path string) (*os.File, error) {
				f, _, err := OpenAndValidateFile(path, 0)
				return f, err
			},
		},
		{name: "an import archive", leaf: "export.tar.gz", open: OpenImportArchive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(allowed, tc.leaf)
			if err := os.WriteFile(path, []byte("from a subst drive"), 0o600); err != nil {
				t.Fatal(err)
			}
			logWhetherTheNamesDiffer(t, path)
			f, err := tc.open(path)
			if err != nil {
				t.Fatalf("open(%s) error = %v, want the file", path, err)
			}
			_ = f.Close()
		})
	}
}

// substDrive makes the first free drive letter from Z down stand for dir with
// subst, removes it when the test ends, and returns it as "X:". A runner with
// no free letter skips the test, since nothing else stands in for one.
func substDrive(t *testing.T, dir string) string {
	t.Helper()
	for letter := 'Z'; letter >= 'H'; letter-- {
		drive := string(letter) + ":"
		if _, err := os.Stat(drive + `\`); err == nil {
			continue
		}
		if out, err := exec.CommandContext(t.Context(), "subst", drive, dir).CombinedOutput(); err != nil {
			t.Logf("subst %s %s: %v: %s", drive, dir, err, out)
			continue
		}
		t.Cleanup(func() {
			// t.Context() is already canceled when a cleanup runs.
			if out, err := exec.CommandContext(context.Background(), "subst", drive, "/D").CombinedOutput(); err != nil {
				t.Errorf("subst %s /D: %v: %s", drive, err, out)
			}
		})
		return drive
	}
	t.Skip("no free drive letter to make a subst drive with")
	return ""
}

// logWhetherTheNamesDiffer says whether the descriptor of path names it apart
// from the name its path resolves to, which is what makes the case above more
// than an ordinary upload: a Windows release that named both alike would
// still pass it, proving less.
func logWhetherTheNamesDiffer(t *testing.T, path string) {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	name, known, err := descriptorPath(f)
	if err != nil || !known {
		t.Fatalf("descriptorPath(%s) = %q, %v, %v; want the file named", path, name, known, err)
	}
	if strings.EqualFold(name, canonical) {
		t.Logf("the descriptor names %s as its path resolves, so the drive was not told apart", canonical)
		return
	}
	t.Logf("the descriptor names %s, its path resolves to %s", name, canonical)
}
