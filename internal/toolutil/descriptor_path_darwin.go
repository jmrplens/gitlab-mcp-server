// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build darwin

// descriptor_path_darwin.go names the file an open descriptor holds, through
// fcntl(F_GETPATH).

package toolutil

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// descriptorPath names the file f holds, as fcntl(F_GETPATH) reports it: the
// path the kernel has for the vnode the descriptor refers to, not the path it
// was opened by, so a directory above the file swapped for a symlink before
// the open shows here as the directory the open reached.
//
// The kernel writes the NUL-terminated path into a buffer of MAXPATHLEN bytes
// the caller passes. golang.org/x/sys/unix wraps libSystem's fcntl only with
// an integer or a lock argument, and a buffer's address passed as that integer
// is a uintptr outside a call the compiler knows to keep the buffer alive and
// in place for, which the unsafe.Pointer rules forbid. So the call is made
// through the raw syscall interface the package exposes for Darwin, whose
// argument list is where those rules allow the conversion; staticcheck flags
// its syscall number as deprecated in favor of the libSystem wrappers, which
// cannot carry the buffer.
//
// A descriptor F_GETPATH cannot name is answered with an error, unlike a link
// the Linux half cannot read: /proc missing is a property of the whole
// process, while every macOS descriptor can be asked, so a failure here is
// about the one file (a vnode the kernel has no path for, a file removed
// since the open), and the caller refuses it rather than taking it to lie
// where its path was checked. Fd puts f in blocking mode, which changes
// nothing for the regular file or the directory it is asked about.
func descriptorPath(f *os.File) (name string, known bool, err error) {
	buf := make([]byte, unix.PathMax)
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, f.Fd(), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&buf[0]))) //nolint:staticcheck // SA1019: the libSystem fcntl wrapper takes no buffer, as the comment says
	runtime.KeepAlive(f)
	if errno != 0 {
		return "", false, fmt.Errorf("fcntl(F_GETPATH): %w", errno)
	}
	return unix.ByteSliceToString(buf), true, nil
}

// rootNameStandsFor answers name, what the descriptor d of the allowed
// directory root named, as the root's name when it may stand for root, and
// nothing otherwise. F_GETPATH names a directory as its resolved path does but
// in the case the volume stores, which a root written in another case on a
// case-insensitive volume differs from, so a difference of case alone is kept
// when the volume d is on says it ignores case. On a case-sensitive volume the
// path resolves in the case it is written, and a name that differs only in
// case is another directory a link swapped in for the root led to; that, any
// other difference, and a volume that cannot say, are not taken as the root's.
func rootNameStandsFor(d *os.File, name, root string) (string, bool) {
	if name == root {
		return name, true
	}
	if !strings.EqualFold(name, root) {
		return "", false
	}
	if insensitive, err := volumeIgnoresCase(d); err != nil || !insensitive {
		return "", false
	}
	return name, true
}

// searchOnlyOpen is the access [openRootDir] opens a directory above an
// allowed root with: O_SEARCH, a descriptor only to look names up in, which
// needs search permission on the directory and not read permission.
const searchOnlyOpen = unix.O_SEARCH

// pcCaseSensitive is _PC_CASE_SENSITIVE of <sys/unistd.h>, the pathconf
// question whose answer is 1 on a case-sensitive volume and 0 on one that
// ignores case. golang.org/x/sys/unix does not define it.
const pcCaseSensitive = 11

// volumeIgnoresCase asks fpathconf(_PC_CASE_SENSITIVE) whether the volume
// the descriptor d is on ignores case.
func volumeIgnoresCase(d *os.File) (bool, error) {
	sensitive, err := caseSensitivity(int(d.Fd()))
	runtime.KeepAlive(d)
	if err != nil {
		return false, fmt.Errorf("fpathconf(_PC_CASE_SENSITIVE): %w", err)
	}
	return sensitive == 0, nil
}

// caseSensitivity is fpathconf(fd, _PC_CASE_SENSITIVE). It is a variable
// because every volume a macOS runner offers to a test is the one its disk was
// formatted with, so a test replaces it to take the answer that volume does
// not give.
var caseSensitivity = func(fd int) (int, error) {
	return unix.Fpathconf(fd, pcCaseSensitive)
}
