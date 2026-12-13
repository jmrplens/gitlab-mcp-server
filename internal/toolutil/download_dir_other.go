// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !unix

// download_dir_other.go holds the directory a download is written into by one
// handle, through [os.Root], and makes, renames and removes the download's
// file relative to it, so no step after the open reaches the directory by its
// path again.

package toolutil

import "os"

// downloadDir is the directory a download is written into, held open from
// before its temporary file is created until after that file is renamed over
// the destination. name is the path it was opened by, which every file this
// returns is named under.
type downloadDir struct {
	root *os.Root
	name string
}

// openDownloadDir opens the directory dir, which the caller resolved through
// symlinks and confined to the allowed download directories, to hold it.
//
// The open follows a junction or a symlink swapped in since for dir or for a
// directory above it, as every open by path does here, which is what the
// check on the temporary file's own name after the create catches
// ([openedOutsideRoots]).
func openDownloadDir(dir string) (*downloadDir, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &downloadDir{root: root, name: dir}, nil
}

// create makes the file name in d for writing and refuses anything already
// there. On Windows the create is NtCreateFile relative to d's handle with
// FILE_CREATE, which fails on an existing name, a link included, so the file
// created is always a new one this process made, in d.
func (d *downloadDir) create(name string) (*os.File, error) {
	return d.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// rename moves the file oldName in d over newName in d. On Windows that is the
// file opened relative to d's handle, without following a link at it, and
// renamed by its handle with FILE_RENAME_INFORMATION_EX naming d's handle as
// the directory of the new name, with POSIX semantics where the file system
// offers them and FILE_RENAME_INFORMATION where it does not. Either replaces
// the entry at newName rather than following it.
func (d *downloadDir) rename(oldName, newName string) error {
	return d.root.Rename(oldName, newName)
}

// remove removes the file name from d.
func (d *downloadDir) remove(name string) error {
	return d.root.Remove(name)
}

// sync does nothing here. On Windows, (*os.File).Sync is FlushFileBuffers,
// which needs a handle opened for writing, and the os package opens a
// directory for reading only, so no directory can be flushed through it; a
// rename there is as durable as the filesystem makes its own metadata.
func (*downloadDir) sync() error {
	return nil
}

// close releases the handle d holds.
func (d *downloadDir) close() error {
	return d.root.Close()
}
