// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// file_utils_unix.go opens caller-supplied local paths without following a
// symlink at the leaf, which is the containment the surrounding checks in
// file_utils.go describe but cannot enforce on their own, and refuses an
// import archive whose permission bits let somebody else write it.

package toolutil

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// refuseWritableArchive returns canonicalPath, or refuses an import archive
// that its group or the world may write, since anybody it lets in could replace
// the archive's contents before the import reads them.
func refuseWritableArchive(canonicalPath string, info os.FileInfo) (string, error) {
	if info.Mode().Perm()&0o022 != 0 {
		return "", fmt.Errorf("archive %s must not be group/world-writable", canonicalPath)
	}
	return canonicalPath, nil
}

// openLeafNoFollow opens path for reading and refuses a symlink at the leaf.
//
// The Lstat that precedes it proves what the path named a moment ago, not what
// os.Open would open now: os.Open follows symlinks, so a local principal able
// to write in an allowed root (the OS temp directory is always one, and /tmp is
// world-writable) can swap the leaf between the two syscalls and redirect the
// read to any file this process can read. O_NOFOLLOW moves the refusal into the
// open itself, where the kernel resolves the last component, so the check and
// the use are one operation.
//
// The same swap can put a FIFO at the leaf, whose open for reading waits for a
// writer, and no context reaches a blocked open(2). O_NONBLOCK makes that open
// return at once, so the caller's Stat on the descriptor refuses what is not a
// regular file; on a regular file the flag changes nothing, since reading one
// never waits in the sense it governs.
func openLeafNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // the caller resolves the path through symlinks and confines it to the allowed directories
}

// openRootDir opens the allowed directory root to name it, and refuses
// anything else. An allowed directory replaced by a FIFO since it was
// resolved would hold a plain open for reading until a writer came, before
// any check on what it opened could run; O_DIRECTORY refuses it in the open
// itself, and O_NONBLOCK keeps the open from waiting in any case.
//
// root resolved through symlinks, so none of its names is one. The open walks
// it from / one name at a time with O_NOFOLLOW, each name opened in the
// directory the one before it reached, so a symlink swapped in since, for the
// root or for any directory above it, fails the open rather than being
// followed. The descriptor is then the directory the root's own names reach,
// and the name it gives is the root's, never that of a directory a link led
// to, which on macOS can differ from the root's only in case and on a
// case-sensitive volume, or across a mount, be another directory. A
// directory above the root is opened only to look names up in
// ([searchOnlyOpen]), so the walk asks of it no more than a path lookup
// would, search permission and not read permission; the root itself is
// opened for reading, as it was before the walk.
func openRootDir(root string) (*os.File, error) {
	const (
		above = searchOnlyOpen | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
		dir   = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	)
	fd := unix.AT_FDCWD
	names := append([]string{"/"}, strings.FieldsFunc(root, func(r rune) bool { return r == '/' })...)
	for i, name := range names {
		flags := above
		if i == len(names)-1 {
			flags = dir
		}
		next, err := unix.Openat(fd, name, flags, 0)
		if fd != unix.AT_FDCWD {
			_ = unix.Close(fd)
		}
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: root, Err: err}
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), root), nil
}

// createNewLeafNoFollow creates path for writing, readable by the owner alone,
// and refuses anything already there, a symlink at the leaf included.
//
// O_EXCL alone refuses a symlink whatever it points at, which POSIX
// specifies; O_NOFOLLOW is kept beside it so the refusal does not rest on one
// flag's reading of the standard. Nothing is ever truncated here: a download
// replaces its destination by renaming a file this created over it.
func createNewLeafNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) // the caller resolves the directory through symlinks and confines it to the allowed directories
}
