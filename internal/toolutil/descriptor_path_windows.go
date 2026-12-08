// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

// descriptor_path_windows.go names the file an open handle holds, through
// GetFinalPathNameByHandle.

package toolutil

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// descriptorPathUnsupported reports whether err is GetFinalPathNameByHandle
// saying the volume's driver does not implement it, which it says for every
// handle on that volume: ERROR_INVALID_FUNCTION or ERROR_NOT_SUPPORTED, what a
// RAM disk such as ImDisk and some virtual and network drivers answer. These
// are the two that CPython's ntpath.realpath also takes for a volume that
// cannot name a path rather than a path that is wrong.
func descriptorPathUnsupported(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED)
}

// descriptorPath names the file f holds, as GetFinalPathNameByHandle resolves
// it: through every junction and symlink the open crossed, so a directory
// above the file swapped for a junction before the open shows here as the
// directory the open reached. The flags are zero, FILE_NAME_NORMALIZED with
// VOLUME_NAME_DOS, which golang.org/x/sys/windows does not name: the
// normalized name on the drive letter it is mounted at.
func descriptorPath(f *os.File) (name string, known bool, err error) {
	var buf [windows.MAX_LONG_PATH]uint16
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], windows.MAX_LONG_PATH, 0)
	if err != nil {
		return "", false, err
	}
	return finalPathName(windows.UTF16ToString(buf[:n])), true, nil
}

// finalPathName writes a name GetFinalPathNameByHandle returned in the form
// filepath.EvalSymlinks gives the allowed directories: without the \\?\ prefix
// the call adds, and with a network path's \\?\UNC\ written back as \\.
func finalPathName(raw string) string {
	if rest, network := strings.CutPrefix(raw, `\\?\UNC\`); network {
		return `\\` + rest
	}
	return strings.TrimPrefix(raw, `\\?\`)
}
