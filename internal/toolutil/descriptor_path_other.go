// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !linux && !windows

// descriptor_path_other.go is the half of descriptorPath for the platforms
// where no call this module can make names the file a descriptor holds.

package toolutil

import "os"

// descriptorPath reports that the platform cannot name the file f holds. macOS
// has fcntl(F_GETPATH), which golang.org/x/sys/unix does not wrap, so an
// import archive there is held by the checks on its path and its descriptor
// alone, as it was before descriptorPath existed.
func descriptorPath(*os.File) (name string, known bool, err error) {
	return "", false, nil
}
