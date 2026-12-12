// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package toolutil

import (
	"context"
	"errors"
	"fmt"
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
// volume serial number of its handle and the one a handle of the directory
// told when it was held, also when the file was opened through a subst drive
// that stands for that directory, and that a root that cannot be opened or a
// file whose handle is closed tells no volume, which refuses the file.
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

	held := holdRoot(dir)
	if held.serialErr != nil {
		t.Fatalf("holdRoot(%s) told no volume: %v", dir, held.serialErr)
	}
	if same, sameErr := descriptorOnRootVolume(f, held.serial); sameErr != nil || !same {
		t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want the file on its directory's volume", dir, same, sameErr)
	}
	if missing := holdRoot(filepath.Join(dir, "missing")); missing.serialErr == nil {
		t.Errorf("holdRoot(missing) told the volume %d, want no volume told", missing.serial)
	}

	closed, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	if same, sameErr := descriptorOnRootVolume(closed, held.serial); sameErr == nil || same {
		t.Errorf("descriptorOnRootVolume(closed) = %v, %v; want no volume told", same, sameErr)
	}

	t.Run("through a subst drive", func(t *testing.T) {
		drive := substDrive(t, dir)
		through, openErr := os.Open(drive + `\upload.bin`)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer func() { _ = through.Close() }()
		if same, sameErr := descriptorOnRootVolume(through, held.serial); sameErr != nil || !same {
			t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want the file on its directory's volume", dir, same, sameErr)
		}
	})
}

// TestDescriptorOnRootVolume_RootOnAnotherOrNoVolume_RefusesTheFile verifies
// a file is not told to lie on the root's volume when the root's handle told
// a different volume serial number when it was held, which is what a junction
// swapped in above the file onto a second volume leaves, and that a root whose
// handle told no volume then is held with the reason, which
// [unnamedOnRootVolume] refuses the file for without asking the file's
// volume. The serial is read once, from the handle that names the root, and
// is not read again when the file is checked.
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
		name      string
		root      func() (uint32, error)
		wantErr   error
		wantAsked []string
	}{
		{
			name:      "a root on another volume",
			root:      func() (uint32, error) { return 2, nil },
			wantAsked: []string{dir, "file"},
		},
		{
			name:      "a root with no volume to tell",
			root:      func() (uint32, error) { return 0, errNoVolume },
			wantErr:   errNoVolume,
			wantAsked: []string{dir},
		},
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
			held := holdRoot(dir)
			if !errors.Is(held.serialErr, tc.wantErr) {
				t.Errorf("holdRoot(%s) = %+v; want the volume's answer %v", dir, held, tc.wantErr)
			}
			if held.serialErr == nil {
				if same, sameErr := descriptorOnRootVolume(f, held.serial); same || sameErr != nil {
					t.Errorf("descriptorOnRootVolume(%s) = %v, %v; want false, nil", dir, same, sameErr)
				}
			}
			if !slices.Equal(asked, tc.wantAsked) {
				t.Errorf("volume serial asked of %q, want of %q: the root's handle when held, then the file's when a volume was told", asked, tc.wantAsked)
			}
		})
	}
}

// TestOpenAndValidateFile_OnARAMDiskWhoseRootIsSwappedAfterTheHold_IsRefused
// verifies, on two RAM disks whose driver does not implement
// GetFinalPathNameByHandle, that an upload whose allowed root is swapped for a
// junction onto the second RAM disk after the roots were held, and before the
// upload is opened, is refused, and that an upload that never leaves its root
// is accepted. Neither the root nor the file can be named there, so the
// volume serial number is all that tells the two disks apart, and the root's
// is the one read when the roots were held: read again when the file is
// checked, the root would be read through the junction on the second disk and
// the file found there would pass.
//
// ImDisk makes the disks, which CI installs on its Windows leg and which a
// machine without it does not have; the test skips there and says so, as it
// does when the disks cannot be made (ImDisk needs an elevated session), when
// this Windows release names their handles after all, or when the two disks
// carry the same serial number. Where it skips, the seams of
// [TestOpenAndValidateFile_ARootSwappedAfterTheHold_IsHeldToTheVolumeReadThen]
// stand in for the disks.
func TestOpenAndValidateFile_OnARAMDiskWhoseRootIsSwappedAfterTheHold_IsRefused(t *testing.T) {
	if _, err := exec.LookPath("imdisk"); err != nil {
		t.Skipf("ImDisk is not installed (%v), so no volume that cannot name a handle can be mounted here; CI installs it with choco install imdisk-toolkit", err)
	}
	first, second := ramDisk(t), ramDisk(t)
	if serial := unnamedVolumeSerial(t, first); serial == unnamedVolumeSerial(t, second) {
		t.Skipf("the RAM disks %s and %s carry the same volume serial number %08X, which only a handle's name could tell apart", first, second, serial)
	}

	cases := []struct {
		name    string
		swap    bool
		wantErr string
	}{
		{name: "an upload that never leaves the root"},
		{
			name:    "the root swapped for a junction onto the second RAM disk",
			swap:    true,
			wantErr: "is not on the volume of an allowed directory holding its path",
		},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed := filepath.Join(first+`\`, fmt.Sprintf("case-%d", i), "allowed")
			elsewhere := filepath.Join(second+`\`, fmt.Sprintf("case-%d", i), "allowed")
			if err := errors.Join(os.MkdirAll(allowed, 0o700), os.MkdirAll(elsewhere, 0o700)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(elsewhere, "upload.bin"), []byte("secret!"), 0o600); err != nil {
				t.Fatal(err)
			}
			upload := uploadInTheOnlyRoot(t, allowed)
			if tc.swap {
				swapRootBeforeTheStat(t, upload, allowed, elsewhere)
			}
			f, _, err := OpenAndValidateFile(upload, 0)
			uploadAnswered(t, f, err, tc.wantErr)
		})
	}
}

// swapRootBeforeTheStat swaps the allowed directory root for a junction to
// target when the stat that follows the resolution of upload's path runs,
// which is after the roots were held and before the upload is opened.
func swapRootBeforeTheStat(t *testing.T, upload, root, target string) {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(upload)
	if err != nil {
		t.Fatal(err)
	}
	replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
		if name == canonical {
			if swapErr := errors.Join(os.Rename(root, root+"-moved"), linkDirectory(t, target, root)); swapErr != nil {
				t.Errorf("swap %s for a junction to %s: %v", root, target, swapErr)
			}
		}
		return os.Lstat(name)
	})
}

// ramDisk mounts a 64 MiB NTFS RAM disk with ImDisk on the first free drive
// letter from Z down, removes it when the test ends, and returns it as "X:".
// A session that cannot make one skips the test.
func ramDisk(t *testing.T) string {
	t.Helper()
	return driveLetterFor(t, "an ImDisk RAM",
		func(ctx context.Context, drive string) *exec.Cmd {
			return exec.CommandContext(ctx, "imdisk", "-a", "-s", "64M", "-m", drive, "-p", "/fs:ntfs /q /y")
		},
		func(ctx context.Context, drive string) *exec.Cmd {
			// -D rather than -d: a scanner still holding a handle on the
			// volume would refuse the graceful removal, and nothing on a
			// test's RAM disk is kept. -R, the emergency removal, takes a
			// unit number only and refuses a drive letter.
			return exec.CommandContext(ctx, "imdisk", "-D", "-m", drive)
		})
}

// unnamedVolumeSerial is the volume serial number of a file made on drive,
// whose handle the test needs GetFinalPathNameByHandle unable to name: when
// this Windows release names it, the test skips, since the file would be held
// by its name and the volume would not be asked.
func unnamedVolumeSerial(t *testing.T, drive string) uint32 {
	t.Helper()
	probe := filepath.Join(drive+`\`, "probe.bin")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(probe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if name, _, nameErr := descriptorPath(f); nameErr == nil {
		t.Skipf("the RAM disk %s names its handles (%s), so the volume serial number is never asked", drive, name)
	}
	serial, err := volumeSerial(f)
	if err != nil {
		t.Fatalf("volume serial number of %s: %v", probe, err)
	}
	return serial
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
	saved := readRoot
	readRoot = func(r string) heldRoot {
		held := holdRoot(r)
		held.named = ""
		return held
	}
	f, err := open(path)
	readRoot = saved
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
// by trying them; kind names the drive in the skip. A mount that fails after
// it took the letter (ImDisk attaches the disk before it runs the formatter,
// and leaves it attached when the formatter cannot start) is unmounted before
// the skip: the letter was free before the command, so it is this test's.
func driveLetterFor(t *testing.T, kind string, mount, unmount func(ctx context.Context, drive string) *exec.Cmd) string {
	t.Helper()
	inUse, err := windows.GetLogicalDrives()
	if err != nil {
		t.Skipf("GetLogicalDrives: %v; cannot pick a free letter to make %s drive with", err, kind)
	}
	// t.Context() is already canceled when a cleanup runs.
	remove := func(drive string) error {
		unmounted := unmount(context.Background(), drive)
		if out, unmountErr := unmounted.CombinedOutput(); unmountErr != nil {
			return fmt.Errorf("%s: %w: %s", unmounted, unmountErr, out)
		}
		return nil
	}
	for letter := 'Z'; letter >= 'H'; letter-- {
		bit := uint32(1) << (letter - 'A')
		if inUse&bit != 0 {
			continue
		}
		drive := string(letter) + ":"
		mounted := mount(t.Context(), drive)
		if out, mountErr := mounted.CombinedOutput(); mountErr != nil {
			left := ""
			if now, nowErr := windows.GetLogicalDrives(); nowErr == nil && now&bit != 0 {
				left = "; the drive it left was removed"
				if removeErr := remove(drive); removeErr != nil {
					left = "; the drive it left could not be removed: " + removeErr.Error()
				}
			}
			t.Skipf("cannot make %s drive: %s: %v: %s%s", kind, mounted, mountErr, out, left)
		}
		t.Cleanup(func() {
			if removeErr := remove(drive); removeErr != nil {
				t.Error(removeErr)
			}
		})
		return drive
	}
	t.Skipf("no free drive letter to make %s drive with", kind)
	return ""
}
