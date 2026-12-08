// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build darwin

// descriptor_path_darwin.go names the file an open descriptor holds, through
// fcntl(F_GETPATH).

package toolutil

import (
	"os"
	"runtime"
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
// A descriptor it cannot ask, which is what a closed f gives, is reported as a
// file it cannot name rather than an error, as the Linux half does. Fd puts f
// in blocking mode, which changes nothing for the regular file or the
// directory it is asked about.
func descriptorPath(f *os.File) (name string, known bool, err error) {
	buf := make([]byte, unix.PathMax)
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, f.Fd(), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&buf[0]))) //nolint:staticcheck // SA1019: the libSystem fcntl wrapper takes no buffer, as the comment says
	runtime.KeepAlive(f)
	if errno != 0 {
		return "", false, nil //nolint:nilerr // a descriptor it cannot ask is a file it cannot name, as the comment says
	}
	return unix.ByteSliceToString(buf), true, nil
}

// descriptorPathUnsupported reports whether err is a volume saying it cannot
// name any handle. descriptorPath gives no error here, so none is.
func descriptorPathUnsupported(error) bool {
	return false
}
