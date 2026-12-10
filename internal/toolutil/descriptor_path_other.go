// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !linux && !windows && !darwin

// descriptor_path_other.go is the half of descriptorPath for the platforms
// where no call this module can make names the file a descriptor holds.

package toolutil

import "os"

// descriptorPath reports that the platform cannot name the file f holds, so a
// file opened there is held by the checks on its path and its descriptor
// alone, as it was before descriptorPath existed. Linux, macOS and Windows
// each have a half of their own that names it.
func descriptorPath(*os.File) (name string, known bool, err error) {
	return "", false, nil
}

// searchOnlyOpen is the access [openRootDir] opens a directory above an
// allowed root with on a Unix system other than Linux and macOS: reading,
// since no search-only open is common to them, so a directory there that can
// be searched but not read leaves the root unnamed.
const searchOnlyOpen = os.O_RDONLY

// rootNameStandsFor is never asked here, since no descriptor is named, and
// answers nothing.
func rootNameStandsFor(*os.File, string, string) (string, bool) {
	return "", false
}
