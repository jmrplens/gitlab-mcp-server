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

// rootNameStandsFor answers name, what a descriptor of the allowed directory
// root named, as the root's name when it may stand for root, and nothing
// otherwise. F_GETPATH names a directory as its resolved path does but in the
// case the volume stores, which a root written in another case on a
// case-insensitive volume differs from; any other difference was reached
// through a link swapped in for the root, or a directory above it, when the
// root was opened, and is not taken as the root's.
func rootNameStandsFor(name, root string) (string, bool) {
	if !strings.EqualFold(name, root) {
		return "", false
	}
	return name, true
}
