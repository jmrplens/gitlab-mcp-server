// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !unix

// file_utils_other.go carries the leaf-open primitive for platforms with no
// O_NOFOLLOW, which relies on the surrounding Lstat and post-open Stat checks
// in file_utils.go alone. A download's exclusive create lives with the
// directory it is made in, in download_dir_other.go.

package toolutil

import "os"

// refuseWritableArchive returns canonicalPath. The permission bits Go reports
// on Windows are synthesized from the read-only attribute, so a file anybody
// may write and a file only its owner may write both read 0666: they say
// nothing about who else can write the archive, and there is nothing to refuse
// on them.
func refuseWritableArchive(canonicalPath string, _ os.FileInfo) (string, error) {
	return canonicalPath, nil
}

// openLeafNoFollow opens path for reading.
//
// Windows has no O_NOFOLLOW, so the leaf swap [openLeafNoFollow] refuses on
// unix is refused here only by the caller's Lstat before the open and its Stat
// on the descriptor after it. Both still run, and both still catch a leaf that
// is not a regular file; what is missing is the guarantee that the file opened
// is the file that was checked, which [OpenImportArchive] restores for an
// import archive by holding the descriptor to the file its checks read with
// [os.SameFile].
func openLeafNoFollow(path string) (*os.File, error) {
	return os.Open(path) // the caller resolves the path through symlinks and confines it to the allowed directories
}

// openRootDir opens the allowed directory root to name it. Nothing here waits
// on the open the way a Unix FIFO's does, so a plain open is enough.
func openRootDir(root string) (*os.File, error) {
	return os.Open(root) // root is an allowed directory, resolved through symlinks
}
