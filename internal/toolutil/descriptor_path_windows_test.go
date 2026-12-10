// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package toolutil

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// TestDescriptorOnRootVolume_TellsTheVolumeOfTheFileFromTheRoots verifies a
// file is told to lie on the volume of the directory that holds it, by the
// volume serial number of a handle of each, also when it was opened through a
// subst drive that stands for that directory, and that a root that cannot be
// opened or a file whose handle is closed tells no volume, which refuses the
// file.
func TestDescriptorOnRootVolume_TellsTheVolumeOfTheFileFromTheRoots(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.bin")
	if err := os.WriteFile(path, []byte("on a volume"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	if same, sameErr := descriptorOnRootVolume(f, dir); sameErr != nil || !same {
		t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want the file on its directory's volume", dir, same, sameErr)
	}
	if same, sameErr := descriptorOnRootVolume(f, filepath.Join(dir, "missing")); sameErr == nil || same {
		t.Errorf("descriptorOnRootVolume(missing) = %v, %v; want no volume told", same, sameErr)
	}

	closed, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	if same, sameErr := descriptorOnRootVolume(closed, dir); sameErr == nil || same {
		t.Errorf("descriptorOnRootVolume(closed) = %v, %v; want no volume told", same, sameErr)
	}

	t.Run("through a subst drive", func(t *testing.T) {
		drive := substDrive(t, dir)
		through, openErr := os.Open(drive + `\upload.bin`)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer func() { _ = through.Close() }()
		if same, sameErr := descriptorOnRootVolume(through, dir); sameErr != nil || !same {
			t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want the file on its directory's volume", dir, same, sameErr)
		}
	})
}

// TestDescriptorOnRootVolume_RootOnAnotherOrNoVolume_RefusesTheFile verifies
// a file is not told to lie on the root's volume when the root's handle tells
// a different volume serial number, which is what a junction swapped in above
// the file onto a second volume leaves, or tells none at all, since only
// matching serials accept a file whose handle could not be named.
func TestDescriptorOnRootVolume_RootOnAnotherOrNoVolume_RefusesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.bin")
	if err := os.WriteFile(path, []byte("on a volume"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	errNoVolume := errors.New("no volume to tell")

	cases := []struct {
		name    string
		root    func() (uint32, error)
		wantErr error
	}{
		{name: "a root on another volume", root: func() (uint32, error) { return 2, nil }},
		{name: "a root with no volume to tell", root: func() (uint32, error) { return 0, errNoVolume }, wantErr: errNoVolume},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			replaceForTest(t, &handleVolumeSerial, func(h *os.File) (uint32, error) {
				if h == f {
					asked = append(asked, "file")
					return 1, nil
				}
				asked = append(asked, h.Name())
				return tc.root()
			})
			same, sameErr := descriptorOnRootVolume(f, dir)
			if same || !errors.Is(sameErr, tc.wantErr) {
				t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want false, %v", dir, same, sameErr, tc.wantErr)
			}
			if want := []string{"file", dir}; !slices.Equal(asked, want) {
				t.Errorf("volume serial asked of %q, want of %q: the file's handle, then the root's", asked, want)
			}
		})
	}
}

// acceptedFromRootOnDrive makes allowed, a directory on a drive letter that
// stands for another name, the only allowed root, and verifies an upload and
// an import archive read from it are refused while the root is held only to
// the name its path resolves to, and accepted once it is held to the name a
// descriptor of it gives as well. The refusal is what shows the drive told
// the names apart: a Windows release that named the file as its path resolves
// would be accepted either way, which proves nothing here, so the case skips
// then rather than pass as an ordinary upload.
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
			refusedWithoutTheRootsDescriptorName(t, path, tc.open)
			f, err := tc.open(path)
			if err != nil {
				t.Fatalf("open(%s) error = %v, want the file", path, err)
			}
			_ = f.Close()
		})
	}
}

// refusedWithoutTheRootsDescriptorName verifies open refuses path as outside
// the allowed directories while no root can be named by a descriptor of it,
// and skips the test when open accepts it then, since the descriptor named the
// file as its path resolves and the drive was not told apart.
func refusedWithoutTheRootsDescriptorName(t *testing.T, path string, open func(string) (*os.File, error)) {
	t.Helper()
	saved := openedRootPath
	openedRootPath = func(string) (string, bool) { return "", false }
	f, err := open(path)
	openedRootPath = saved
	if err == nil {
		_ = f.Close()
		t.Skipf("open(%s) accepted the file with no root named by a descriptor: the descriptor names it as its path resolves, so the drive was not told apart", path)
	}
	if !strings.Contains(err.Error(), "outside allowed") {
		t.Fatalf("open(%s) without the root's descriptor name error = %v, want it refused as outside the allowed directories", path, err)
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

// driveLetterFor runs the command mount builds for the first drive letter from
// Z down that GetLogicalDrives does not report in use, runs the one unmount
// builds for that letter when the test ends, and returns the letter as "X:".
// The test skips when no letter is free or the command fails for the free one:
// the letter is not the cause then, and every other letter would fail the same
// way (net use waiting seconds on a share it cannot map), so nothing is gained
// by trying them; kind names the drive in the skip.
func driveLetterFor(t *testing.T, kind string, mount, unmount func(ctx context.Context, drive string) *exec.Cmd) string {
	t.Helper()
	inUse, err := windows.GetLogicalDrives()
	if err != nil {
		t.Skipf("GetLogicalDrives: %v; cannot pick a free letter to make %s drive with", err, kind)
	}
	for letter := 'Z'; letter >= 'H'; letter-- {
		if inUse&(uint32(1)<<(letter-'A')) != 0 {
			continue
		}
		drive := string(letter) + ":"
		mounted := mount(t.Context(), drive)
		if out, mountErr := mounted.CombinedOutput(); mountErr != nil {
			t.Skipf("cannot make %s drive: %s: %v: %s", kind, mounted, mountErr, out)
		}
		t.Cleanup(func() {
			// t.Context() is already canceled when a cleanup runs.
			unmounted := unmount(context.Background(), drive)
			if out, unmountErr := unmounted.CombinedOutput(); unmountErr != nil {
				t.Errorf("%s: %v: %s", unmounted, unmountErr, out)
			}
		})
		return drive
	}
	t.Skipf("no free drive letter to make %s drive with", kind)
	return ""
}
