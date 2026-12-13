// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// download_dir_unix_test.go covers the Unix half of the directory a download
// is held in: what its open refuses, what its exclusive create refuses, and
// that every call on it reports the descriptor's failure under the names the
// caller knows.
package toolutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestOpenDownloadDir_AnythingButADirectory_IsRefusedWithoutWaiting verifies
// the held directory's open refuses a symlink at its own name, which only a
// swap since the name resolved can put there, and anything that is not a
// directory, a FIFO included, without waiting for a writer the way a plain
// open for reading of the FIFO would, which no context could end.
func TestOpenDownloadDir_AnythingButADirectory_IsRefusedWithoutWaiting(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	makeDirs(t, target)
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	regular := filepath.Join(base, "regular")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	fifo := filepath.Join(base, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo() error = %v", err)
	}

	tests := []struct {
		name    string
		dir     string
		wantErr bool
	}{
		{name: "a symlink to a directory", dir: link, wantErr: true},
		{name: "a regular file", dir: regular, wantErr: true},
		{name: "a FIFO", dir: fifo, wantErr: true},
		{name: "a directory", dir: target},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			type answer struct {
				dir *downloadDir
				err error
			}
			done := make(chan answer, 1)
			go func() {
				d, err := openDownloadDir(tt.dir)
				done <- answer{dir: d, err: err}
			}()
			var got answer
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("openDownloadDir(%q) still waiting after 10s, want an answer at once", tt.dir)
			}
			if got.err == nil {
				defer func() { _ = got.dir.close() }()
			}
			if (got.err != nil) != tt.wantErr {
				t.Fatalf("openDownloadDir(%q) error = %v, wantErr %v", tt.dir, got.err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(got.err.Error(), tt.dir) {
				t.Errorf("openDownloadDir(%q) error = %v, want it to name the directory", tt.dir, got.err)
			}
		})
	}
}

// TestDownloadDir_Create_RefusesAnythingAlreadyThere verifies the exclusive
// create a download's temporary file is made with refuses a symlink at the
// name, whatever it points at, and a regular file already there, which it
// would otherwise truncate, and makes a new file readable by its owner alone
// under the held directory's name.
func TestDownloadDir_Create_RefusesAnythingAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "swapped.txt")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	held, err := openDownloadDir(dir)
	if err != nil {
		t.Fatalf("openDownloadDir(%q) error = %v", dir, err)
	}
	t.Cleanup(func() { _ = held.close() })

	tests := []struct {
		name    string
		leaf    string
		wantErr bool
	}{
		{name: "a symlink at the name", leaf: "swapped.txt", wantErr: true},
		{name: "a regular file already there", leaf: "secret.txt", wantErr: true},
		{name: "a new name", leaf: "new.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, createErr := held.create(tt.leaf)
			if (createErr != nil) != tt.wantErr {
				t.Fatalf("create(%q) error = %v, wantErr %v", tt.leaf, createErr, tt.wantErr)
			}
			if tt.wantErr {
				if !errors.Is(createErr, os.ErrExist) && !errors.Is(createErr, unix.ELOOP) {
					t.Errorf("create(%q) error = %v, want it refused as already there", tt.leaf, createErr)
				}
				return
			}
			defer func() { _ = f.Close() }()
			if want := filepath.Join(dir, tt.leaf); f.Name() != want {
				t.Errorf("create(%q).Name() = %q, want %q", tt.leaf, f.Name(), want)
			}
			info, statErr := f.Stat()
			if statErr != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("create(%q) made %v, %v, want a file readable by its owner alone", tt.leaf, info, statErr)
			}
		})
	}
	assertFileHolds(t, target, "secret")
}

// unusableDownloadDir is a held directory named dir whose descriptor no call
// accepts. It is -1 rather than a descriptor this closed, which the process
// could hand to another file opened meanwhile.
func unusableDownloadDir(_ *testing.T, dir string) *downloadDir {
	return &downloadDir{fd: -1, name: dir}
}

// TestDownloadDir_UnusableDescriptor_EveryCallReportsIt verifies that each
// call on a held directory whose descriptor no longer works returns the
// system's error, under the path the caller knows rather than the
// descriptor's number, instead of carrying on as if it had been done.
func TestDownloadDir_UnusableDescriptor_EveryCallReportsIt(t *testing.T) {
	dir := t.TempDir()
	held := unusableDownloadDir(t, dir)

	tests := []struct {
		name string
		call func() error
		want string
	}{
		{name: "create", call: func() error { _, createErr := held.create("new.txt"); return createErr }, want: filepath.Join(dir, "new.txt")},
		{name: "rename", call: func() error { return held.rename("a.txt", "b.txt") }, want: filepath.Join(dir, "b.txt")},
		{name: "remove", call: func() error { return held.remove("a.txt") }, want: filepath.Join(dir, "a.txt")},
		{name: "sync", call: held.sync, want: dir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			callErr := tt.call()
			if !errors.Is(callErr, unix.EBADF) || !strings.Contains(callErr.Error(), tt.want) {
				t.Errorf("%s on an unusable directory error = %v, want EBADF naming %q", tt.name, callErr, tt.want)
			}
		})
	}
}

// TestIgnoringEINTR_AnInterruptedCall_IsMadeAgain verifies a call a signal
// interrupted before it could do anything is made again until it answers
// otherwise, and that its answer, value and error, is what comes back.
func TestIgnoringEINTR_AnInterruptedCall_IsMadeAgain(t *testing.T) {
	errOther := errors.New("refused for its own reason")
	tests := []struct {
		name    string
		answers []error
		wantErr error
		want    int
	}{
		{name: "interrupted twice then done", answers: []error{unix.EINTR, unix.EINTR, nil}, want: 3},
		{name: "interrupted then refused", answers: []error{unix.EINTR, errOther}, wantErr: errOther, want: 2},
		{name: "done at once", answers: []error{nil}, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			got, err := ignoringEINTR(func() (int, error) {
				calls++
				return calls, tt.answers[calls-1]
			})
			if got != tt.want || calls != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("ignoringEINTR() = %d, %v after %d calls; want %d, %v after %d", got, err, calls, tt.want, tt.wantErr, tt.want)
			}
		})
	}
}
