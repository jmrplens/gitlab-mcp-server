// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// download_dir_unix.go holds the directory a download is written into by one
// descriptor, and makes, renames, removes and syncs the download's file
// relative to it with the *at system calls, so no step after the open reaches
// the directory by its path again.

package toolutil

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// downloadDir is the directory a download is written into, held open from
// before its temporary file is created until after that file is renamed over
// the destination. name is the path it was opened by, which every file this
// returns is named under.
type downloadDir struct {
	fd   int
	name string
}

// openDownloadDir opens the directory dir, which the caller resolved through
// symlinks and confined to the allowed download directories, to hold it.
//
// dir names no symlink, so one found at its last name now was swapped in
// since, and O_NOFOLLOW refuses it in the open itself. A directory above it
// swapped the same way is followed, which is what the check on the temporary
// file's own name after the create catches ([openedOutsideRoots]). O_DIRECTORY
// refuses anything but a directory, a FIFO put in its place included, and
// O_NONBLOCK keeps the open from waiting for a writer in any case.
func openDownloadDir(dir string) (*downloadDir, error) {
	fd, err := ignoringEINTR(func() (int, error) {
		return unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: dir, Err: err}
	}
	return &downloadDir{fd: fd, name: dir}, nil
}

// create makes the file name in d for writing, readable by the owner alone,
// and refuses anything already there, a symlink included.
//
// O_EXCL alone refuses a symlink whatever it points at, which POSIX
// specifies; O_NOFOLLOW is kept beside it so the refusal does not rest on one
// flag's reading of the standard. Nothing is ever truncated here: a download
// replaces its destination by renaming a file this created over it.
func (d *downloadDir) create(name string) (*os.File, error) {
	path := filepath.Join(d.name, name)
	fd, err := ignoringEINTR(func() (int, error) {
		return unix.Openat(d.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	})
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// rename moves the file oldName in d over newName in d, with one renameat(2)
// that names d by its descriptor on both sides. Like rename(2) it replaces the
// entry at newName without following it.
func (d *downloadDir) rename(oldName, newName string) error {
	if _, err := ignoringEINTR(func() (struct{}, error) {
		return struct{}{}, unix.Renameat(d.fd, oldName, d.fd, newName)
	}); err != nil {
		return &os.LinkError{Op: "renameat", Old: filepath.Join(d.name, oldName), New: filepath.Join(d.name, newName), Err: err}
	}
	return nil
}

// remove removes the file name from d. A directory found at name is not
// removed, since nothing this makes there is one.
func (d *downloadDir) remove(name string) error {
	if _, err := ignoringEINTR(func() (struct{}, error) {
		return struct{}{}, unix.Unlinkat(d.fd, name, 0)
	}); err != nil {
		return &os.PathError{Op: "unlinkat", Path: filepath.Join(d.name, name), Err: err}
	}
	return nil
}

// sync flushes d to stable storage.
//
// POSIX gives fsync on a file no say over the directory entry that names it,
// so a file synced and then renamed can reach the disk while the rename does
// not; syncing the directory is the only way to make the new name durable.
func (d *downloadDir) sync() error {
	if _, err := ignoringEINTR(func() (struct{}, error) {
		return struct{}{}, unix.Fsync(d.fd)
	}); err != nil {
		return &os.PathError{Op: "fsync", Path: d.name, Err: err}
	}
	return nil
}

// close releases the descriptor d holds.
func (d *downloadDir) close() error {
	return unix.Close(d.fd)
}

// ignoringEINTR runs op again for as long as it is interrupted by a signal
// before it could do anything, which the Go runtime's own preemption signals
// can do to a call into a slow file system (a FUSE or network mount), and
// which the os package retries on the same calls for the same reason.
func ignoringEINTR[T any](op func() (T, error)) (T, error) {
	for {
		v, err := op()
		if !errors.Is(err, unix.EINTR) {
			return v, err
		}
	}
}
