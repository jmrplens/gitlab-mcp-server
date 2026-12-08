// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package toolutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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
// drive the file's descriptor names.
func TestOpenAndValidateFile_FromASubstDrive_IsAccepted(t *testing.T) {
	drive := substDrive(t, t.TempDir())
	acceptedFromRootOnDrive(t, filepath.Join(drive+`\`, "allowed"))
}

// TestOpenAndValidateFile_FromAMappedNetworkDrive_IsAccepted verifies the
// same for a drive letter mapped to a network share: the handle of a file on
// it is named as \\?\UNC\server\share\..., written back as \\server\share\...,
// which no root written with the letter starts with. The share is the
// administrative share of the temp directory's own volume on this machine,
// which an elevated session (a GitHub-hosted runner's) can map; a session
// that cannot skips.
func TestOpenAndValidateFile_FromAMappedNetworkDrive_IsAccepted(t *testing.T) {
	dir := t.TempDir()
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || volume[1] != ':' {
		t.Skipf("the temp directory %s is not on a drive letter to share", dir)
	}
	drive := mappedDrive(t, `\\localhost\`+volume[:1]+`$`)
	acceptedFromRootOnDrive(t, filepath.Join(drive+dir[len(volume):], "allowed"))
}

// TestDescriptorPathUnsupported_TheVolumeCannotName_IsTold verifies the two
// errors a volume whose driver does not implement GetFinalPathNameByHandle
// answers it with are told from any other, wrapped or not.
func TestDescriptorPathUnsupported_TheVolumeCannotName_IsTold(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "ERROR_INVALID_FUNCTION", err: windows.ERROR_INVALID_FUNCTION, want: true},
		{name: "ERROR_NOT_SUPPORTED", err: windows.ERROR_NOT_SUPPORTED, want: true},
		{name: "a wrapped ERROR_NOT_SUPPORTED", err: fmt.Errorf("name: %w", windows.ERROR_NOT_SUPPORTED), want: true},
		{name: "ERROR_ACCESS_DENIED", err: windows.ERROR_ACCESS_DENIED},
		{name: "ERROR_PATH_NOT_FOUND", err: windows.ERROR_PATH_NOT_FOUND},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := descriptorPathUnsupported(tc.err); got != tc.want {
				t.Errorf("descriptorPathUnsupported(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// acceptedFromRootOnDrive makes allowed, a directory on a drive letter that
// stands for another name, the only allowed root, and verifies an upload and
// an import archive read from it are accepted.
func acceptedFromRootOnDrive(t *testing.T, allowed string) {
	t.Helper()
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
			if err := os.WriteFile(path, []byte("from a drive letter"), 0o600); err != nil {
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
	return driveLetterFor(t, "a subst",
		func(ctx context.Context, drive string) *exec.Cmd {
			return exec.CommandContext(ctx, "subst", drive, dir)
		},
		func(ctx context.Context, drive string) *exec.Cmd {
			return exec.CommandContext(ctx, "subst", drive, "/D")
		})
}

// mappedDrive maps the first free drive letter from Z down to share with net
// use, removes the mapping when the test ends, and returns it as "X:". A
// session that cannot map the share, or has no free letter, skips the test.
func mappedDrive(t *testing.T, share string) string {
	t.Helper()
	return driveLetterFor(t, "a mapped network",
		func(ctx context.Context, drive string) *exec.Cmd {
			return exec.CommandContext(ctx, "net", "use", drive, share, "/persistent:no")
		},
		func(ctx context.Context, drive string) *exec.Cmd {
			return exec.CommandContext(ctx, "net", "use", drive, "/delete", "/y")
		})
}

// driveLetterFor runs the command mount builds for the first free drive
// letter from Z down that it succeeds for, runs the one unmount builds for
// that letter when the test ends, and returns the letter as "X:". The test
// skips when no letter succeeds, since nothing else stands in for one; kind
// names the drive in the skip.
func driveLetterFor(t *testing.T, kind string, mount, unmount func(ctx context.Context, drive string) *exec.Cmd) string {
	t.Helper()
	for letter := 'Z'; letter >= 'H'; letter-- {
		drive := string(letter) + ":"
		if _, err := os.Stat(drive + `\`); err == nil {
			continue
		}
		mounted := mount(t.Context(), drive)
		if out, err := mounted.CombinedOutput(); err != nil {
			t.Logf("%s: %v: %s", mounted, err, out)
			continue
		}
		t.Cleanup(func() {
			// t.Context() is already canceled when a cleanup runs.
			unmounted := unmount(context.Background(), drive)
			if out, err := unmounted.CombinedOutput(); err != nil {
				t.Errorf("%s: %v: %s", unmounted, err, out)
			}
		})
		return drive
	}
	t.Skipf("no free drive letter to make %s drive with", kind)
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
