// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// descriptor_path_linux.go names the file an open descriptor holds, through
// the link the kernel keeps for it under /proc/self/fd.

package toolutil

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// searchOnlyOpen is the access [openRootDir] opens a directory above an
// allowed root with: O_PATH, a descriptor only to look names up in, which
// needs search permission on the directory and not read permission.
const searchOnlyOpen = unix.O_PATH

// descriptorPath names the file f holds. The /proc/self/fd link follows the
// file itself, not the path it was opened by, so a directory above it swapped
// for a symlink before the open shows here as the directory the open reached.
// A link it cannot read, which is what /proc not mounted (a minimal container)
// or a closed f gives, is reported as a file it cannot name rather than an
// error, so a file opened there keeps the checks every platform without the
// link has. Fd puts f in blocking mode, which changes nothing for the regular
// file or the directory it is asked about.
func descriptorPath(f *os.File) (name string, known bool, err error) {
	name, readErr := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10))
	if readErr != nil {
		return "", false, nil //nolint:nilerr // a link it cannot read is a file it cannot name, as the comment says
	}
	return name, true, nil
}

// rootNameStandsFor answers name, what a descriptor of the allowed directory
// root named, as the root's name when it may stand for root, and nothing
// otherwise. No drive letter stands for another name here, so a descriptor
// names a directory as its resolved path does, and a name that differs was
// reached through a link swapped in for the root, or a directory above it,
// when the root was opened: it is not taken as the root's. The descriptor
// itself is not asked, since the names alone decide.
func rootNameStandsFor(_ *os.File, name, root string) (string, bool) {
	if name != root {
		return "", false
	}
	return name, true
}
