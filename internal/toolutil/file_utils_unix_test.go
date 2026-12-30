// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// file_utils_unix_test.go contains Unix-only unit tests for file_utils.go that
// need OS-level resource-limit control unavailable on Windows, and for the
// Unix half in file_utils_unix.go.
package toolutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRefuseWritableArchive_GroupOrWorldWritable_IsRefused verifies an import
// archive its group or the world may write is refused, and one only its owner
// writes is accepted under its canonical path. The modes are given rather than
// made on disk, so neither the umask nor the user the tests run as decides
// which bits a case carries.
func TestRefuseWritableArchive_GroupOrWorldWritable_IsRefused(t *testing.T) {
	t.Parallel()
	const canonical = "/srv/imports/project-export.tar.gz"
	for _, tt := range []struct {
		mode    os.FileMode
		refused bool
	}{
		{mode: 0o666, refused: true},
		{mode: 0o620, refused: true},
		{mode: 0o602, refused: true},
		{mode: 0o644},
		{mode: 0o600},
	} {
		t.Run(fmt.Sprintf("%#o", tt.mode), func(t *testing.T) {
			t.Parallel()
			got, err := refuseWritableArchive(canonical, modeOnlyInfo{mode: tt.mode})
			if tt.refused {
				if got != "" || err == nil || !strings.Contains(err.Error(), "group/world-writable") {
					t.Errorf("refuseWritableArchive(%#o) = %q, %v; want the group/world-writable refusal", tt.mode, got, err)
				}
				return
			}
			if got != canonical || err != nil {
				t.Errorf("refuseWritableArchive(%#o) = %q, %v; want %q accepted", tt.mode, got, err, canonical)
			}
		})
	}
}

// TestOpenAndValidateFile_FileDescriptorLimitReached_ReturnsOpenError
// verifies that OpenAndValidateFile surfaces the os.Open error when the
// process runs out of file descriptors after os.Stat has already validated
// the path as a regular file within the size bound.
//
// This exercises the open-failure branch (the `open %s: %w` wrap) that
// cannot be reached with a missing-file or permission-bit trick: tests in
// this suite may run as root, which bypasses DAC permission checks (see
// TestOpenAndValidateFile_UnreadableFile_ReturnsOpenError, which skips in
// that case), and a missing path fails earlier at the os.Stat call instead
// of at os.Open. Temporarily pinning the process's own soft RLIMIT_NOFILE
// below its current descriptor count makes the very next os.Open call fail
// with EMFILE deterministically, regardless of privilege level, and the
// original limit is restored before the test returns.
func TestOpenAndValidateFile_FileDescriptorLimitReached_ReturnsOpenError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.bin")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	var orig syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &orig); err != nil {
		t.Skipf("cannot read RLIMIT_NOFILE: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &orig) })

	// A live Go test binary always holds well more than 3 descriptors
	// (stdio plus runtime-internal fds such as the netpoller), so pinning
	// the soft limit to 3 guarantees the next os.Open has no room left,
	// without needing to enumerate the exact current count.
	tight := syscall.Rlimit{Cur: 3, Max: orig.Max}
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &tight); err != nil {
		t.Skipf("cannot lower RLIMIT_NOFILE: %v", err)
	}

	f, info, err := OpenAndValidateFile(path, 0)

	// Restore immediately so any later test-framework activity in this
	// process is not affected by the tightened limit.
	if restoreErr := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &orig); restoreErr != nil {
		t.Fatalf("restore RLIMIT_NOFILE: %v", restoreErr)
	}

	if f != nil {
		f.Close()
	}
	if err == nil {
		t.Fatal("OpenAndValidateFile(fd limit reached) error = nil, want open error")
	}
	if info != nil {
		t.Errorf("OpenAndValidateFile(fd limit reached) info = %v, want nil", info)
	}
	if !strings.Contains(err.Error(), "open ") {
		t.Errorf("OpenAndValidateFile(fd limit reached) error = %q, want it to mention open", err)
	}
}

// TestOpenLeafNoFollow_SymlinkAtTheLeaf_Refused verifies that the leaf-open
// primitive refuses a symlink at the last path component rather than
// following it, and opens a regular file.
//
// The path checks in file_utils.go run on a path string: EvalSymlinks resolves
// it, Lstat proves the result is a regular file, and only then does the open
// happen. A local principal able to write in an allowed root (the OS temp
// directory is always one, and /tmp is world-writable) can replace the leaf
// with a symlink in between, and os.Open follows one, so the file read is not
// the file that was checked. The refusal has to live in the open itself,
// which is what this pins. The create a download makes is pinned the same way
// in download_dir_unix_test.go.
func TestOpenLeafNoFollow_SymlinkAtTheLeaf_Refused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	link := filepath.Join(dir, "swapped.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	tests := []struct {
		name    string
		open    func(string) (*os.File, error)
		path    string
		wantErr bool
	}{
		{name: "read refuses a symlink at the leaf", open: openLeafNoFollow, path: link, wantErr: true},
		{name: "read opens a regular file", open: openLeafNoFollow, path: target, wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := tt.open(tt.path)
			if err == nil {
				defer func() { _ = f.Close() }()
			}
			if (err != nil) != tt.wantErr {
				t.Fatalf("open(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
			}
		})
	}

	// os.ReadFile follows the symlink, which is exactly what the calls above
	// used to do, and it is what makes their refusals meaningful: the target is
	// readable, so they declined to follow rather than failing to find it.
	if _, err := os.ReadFile(link); err != nil {
		t.Errorf("the symlink target became unreadable, so the refusals above prove nothing: %v", err)
	}
}

// linkDirectory makes link a symlink to the directory target, which is the
// swap a local user able to write in an allowed root can make of a directory
// above a file being uploaded or imported.
func linkDirectory(_ *testing.T, target, link string) error {
	return os.Symlink(target, link)
}

// pointTempDirAt makes dir the OS temp directory for the rest of the test,
// which is one of the allowed roots, and the working directory the roots are
// read from, the other implicit one, so a directory beside it lies outside
// them all even when the test's temporary directories are made below the
// working directory.
func pointTempDirAt(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("TMPDIR", dir)
	replaceForTest(t, &workingDir, func() (string, error) { return dir, nil })
}

// TestHoldRoot_AFIFOInARootsPlace_NamesNothingWithoutWaiting verifies an
// allowed directory replaced by a FIFO is not named and tells no volume, and
// that asking does not wait for a writer the way a plain open for reading of
// the FIFO would, which no context could end.
func TestHoldRoot_AFIFOInARootsPlace_NamesNothingWithoutWaiting(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "root")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo %s: %v", fifo, err)
	}
	done := make(chan heldRoot, 1)
	go func() {
		done <- holdRoot(fifo)
	}()
	select {
	case got := <-done:
		if got.named != "" || got.serialErr == nil {
			t.Errorf("holdRoot(FIFO) = %+v; want nothing named and no volume told", got)
		}
	case <-time.After(5 * time.Second):
		// Give the blocked open its writer, so the goroutine ends with the test.
		if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		t.Fatal("holdRoot waited on a FIFO in an allowed directory's place")
	}
}

// TestHoldRoot_ALinkInARootsPlace_NamesNothing verifies an allowed
// directory that is a symlink when it is named, which a swap put back before
// the file's path resolves would leave unseen by the path checks, is not
// named where the link leads: the name a descriptor of it gives differs from
// the root's resolved path, which off Windows only such a link brings about,
// so a file opened through the link later is not taken to lie in the root.
func TestHoldRoot_ALinkInARootsPlace_NamesNothing(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := linkDirectory(t, outside, root); err != nil {
		t.Fatal(err)
	}
	if named := holdRoot(root).named; named != "" {
		t.Errorf("holdRoot(link to %s) named %q; want nothing named", outside, named)
	}
}

// TestOpenRootDir_ALinkAboveTheRoot_IsRefused verifies the open of an allowed
// directory refuses a symlink in place of a directory above it, as it does one
// in the root's own place, rather than following it to a directory whose name
// a descriptor would then give, and still opens the root and / themselves.
func TestOpenRootDir_ALinkAboveTheRoot_IsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(base, "outside", "root"), 0o700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "parent")
	if err = linkDirectory(t, filepath.Join(base, "outside"), parent); err != nil {
		t.Fatal(err)
	}
	if d, openErr := openRootDir(filepath.Join(parent, "root")); openErr == nil {
		_ = d.Close()
		t.Errorf("openRootDir(%s) through a link above the root error = nil, want a refusal", filepath.Join(parent, "root"))
	}
	opens := func(root string) {
		d, openErr := openRootDir(root)
		if openErr != nil {
			t.Errorf("openRootDir(%s) error = %v, want the directory opened", root, openErr)
			return
		}
		_ = d.Close()
	}
	opens(filepath.Join(base, "outside", "root"))
	opens("/")
}

// TestOpenRootDir_AParentThatCanOnlyBeSearched_OpensTheRoot verifies the walk
// to an allowed directory asks of a directory above it only what a path
// lookup does, search permission, so a root below a parent its user may
// search but not read is opened and named as it was before the walk.
func TestOpenRootDir_AParentThatCanOnlyBeSearched_OpensTheRoot(t *testing.T) {
	if searchOnlyOpen == os.O_RDONLY {
		t.Skip("this platform has no search-only open, so a parent that cannot be read leaves the root unnamed")
	}
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads every directory, so a parent it may only search cannot be made")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "parent")
	root := filepath.Join(parent, "root")
	if err = os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0o100); err != nil { //nolint:gosec // A directory its owner may search but not read is the fixture.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) }) //nolint:gosec // Restores the owner's own access so the test's directory can be removed.
	d, err := openRootDir(root)
	if err != nil {
		t.Fatalf("openRootDir(%s) below a parent that can only be searched error = %v, want the directory opened", root, err)
	}
	_ = d.Close()
}

// changeAfterTheCheck makes the stat [checkImportArchive] runs on archive
// report the regular file it holds and then lets change act on the path,
// which is the window between an import archive's checks and its open that a
// local user able to write in the archive's directory has.
func changeAfterTheCheck(t *testing.T, archive string, change func(path string) error) {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(archive)
	if err != nil {
		t.Fatal(err)
	}
	replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
		info, statErr := os.Lstat(name)
		if statErr != nil || name != canonical {
			return info, statErr
		}
		if changeErr := change(name); changeErr != nil {
			return nil, changeErr
		}
		return info, nil
	})
}

// TestOpenImportArchive_ASwapAfterTheCheck_IsRefused verifies an import
// archive changed between its checks and its open is refused, through the
// real open, and nothing of what replaced it is handed over: a symlink to a
// file this process can read, which the open declines to follow, a FIFO,
// which the open does not wait on and the descriptor check refuses as
// another file, and the same file made group-writable, which the permission
// check on the descriptor refuses. A FIFO opened for reading would wait for
// a writer with no deadline that reaches it, so the open is given ten
// seconds and then the FIFO is opened for writing, which releases a blocked
// reader, rather than hanging the suite.
func TestOpenImportArchive_ASwapAfterTheCheck_IsRefused(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.tar.gz")
	if err := os.WriteFile(secret, []byte("not the archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		change func(path string) error
		want   string
	}{
		{
			name:   "a symlink to another file",
			change: func(path string) error { return errors.Join(os.Remove(path), os.Symlink(secret, path)) },
			want:   "open archive ",
		},
		{
			name:   "a FIFO",
			change: func(path string) error { return errors.Join(os.Remove(path), syscall.Mkfifo(path, 0o600)) },
			want:   "was replaced after it was checked",
		},
		{
			name:   "the same file made group-writable",
			change: func(path string) error { return os.Chmod(path, 0o620) }, //nolint:gosec // Intentionally makes the archive group-writable for the refusal under test.
			want:   "group/world-writable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "export.tar.gz")
			if err := os.WriteFile(archive, []byte("1234"), 0o600); err != nil {
				t.Fatal(err)
			}
			changeAfterTheCheck(t, archive, tt.change)
			type opened struct {
				f   *os.File
				err error
			}
			done := make(chan opened, 1)
			go func() {
				f, err := OpenImportArchive(archive)
				done <- opened{f: f, err: err}
			}()
			var got opened
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Error("OpenImportArchive() blocked on what replaced the archive")
				if w, err := os.OpenFile(archive, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = w.Close()
				}
				got = <-done
			}
			if got.f != nil {
				_ = got.f.Close()
				t.Fatalf("OpenImportArchive() handed over %s, want what replaced the archive refused", got.f.Name())
			}
			if got.err == nil || !strings.Contains(got.err.Error(), tt.want) {
				t.Errorf("OpenImportArchive() error = %v, want one saying %q", got.err, tt.want)
			}
		})
	}
}

// TestOpenRootDir_TheRootItself_IsOpenedForReading verifies that the walk's
// last name, the allowed directory, is opened to be read, unlike the
// directories above it, which are opened only to look names up in. It reads
// the directory rather than counting on a permission, so it holds for the
// superuser as well, whom no permission stops.
func TestOpenRootDir_TheRootItself_IsOpenedForReading(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "inside"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := openRootDir(root)
	if err != nil {
		t.Fatalf("openRootDir(%s) error = %v, want the directory opened", root, err)
	}
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil || len(names) != 1 || names[0] != "inside" {
		t.Errorf("reading the opened root = %v, %v; want the one file in it", names, err)
	}
}

// TestOpenRootDir_DirectoriesAboveTheRoot_AreClosed verifies that the walk
// keeps no descriptor of the directories it crossed: it runs on every file a
// tool opens, so one kept each time would end the process's allowance. The
// kernel hands out the lowest free number, so the next file opened after many
// walks says how many are held; other tests may hold a few of their own.
func TestOpenRootDir_DirectoriesAboveTheRoot_AreClosed(t *testing.T) {
	const walks = 100
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	next := func() uintptr {
		f, openErr := os.Open(root)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer func() { _ = f.Close() }()
		return f.Fd()
	}
	before := next()
	for range walks {
		d, openErr := openRootDir(root)
		if openErr != nil {
			t.Fatalf("openRootDir(%s) error = %v, want the directory opened", root, openErr)
		}
		_ = d.Close()
	}
	if after := next(); after >= before+walks {
		t.Errorf("the next descriptor went from %d to %d over %d walks, want none kept", before, after, walks)
	}
}
