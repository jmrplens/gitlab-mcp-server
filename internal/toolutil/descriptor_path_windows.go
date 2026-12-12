// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

// descriptor_path_windows.go names the file an open handle holds, through
// GetFinalPathNameByHandle.

package toolutil

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

// descriptorOnRootVolume reports whether the file f holds lies on the volume
// whose serial number rootSerial is, the one GetFileInformationByHandle
// reported for a handle of the allowed directory when the roots were held
// ([holdRoot]), by the serial number the same call reports for f's handle. It
// is asked only about a file whose handle GetFinalPathNameByHandle could not
// name, which a volume whose driver does not implement that call answers for
// every handle on it (a RAM disk such as ImDisk and some virtual and network
// drivers, with ERROR_INVALID_FUNCTION or ERROR_NOT_SUPPORTED), so it is what
// tells the volume the root is on from another such volume a junction swapped
// in above the file, or for the root itself, leads onto. The root is not
// opened again here: opened now, a root swapped for such a junction since the
// hold would be read on the volume the junction leads onto, and the file
// there would pass. os.SameFile reads the same call, and only
// [OpenImportArchive] compares with it; an upload is not compared, and would
// gain nothing on Windows, where the FileInfo of a Lstat reads the file's
// index by its path when compared, so after a swap it names the file opened.
//
// A serial number that differs proves another volume; one that matches does
// not prove the same volume, since a volume cloned from another or formatted
// to its serial carries it too. A handle that names nothing has no other
// identity of its volume to offer, so a junction onto such a twin is the swap
// this cannot catch, which SECURITY.md states.
func descriptorOnRootVolume(f *os.File, rootSerial uint32) (bool, error) {
	file, err := handleVolumeSerial(f)
	if err != nil {
		return false, fmt.Errorf("volume of the file opened: %w", err)
	}
	return file == rootSerial, nil
}

// rootVolumeSerial is the serial number of the volume the allowed directory
// whose handle is d lies on, which [holdRoot] reads from the handle it names
// the root by.
func rootVolumeSerial(d *os.File) (uint32, error) {
	serial, err := handleVolumeSerial(d)
	if err != nil {
		return 0, fmt.Errorf("volume of the allowed directory: %w", err)
	}
	return serial, nil
}

// rootNameStandsFor answers name, what a handle of the allowed directory root
// named, as the root's name. On Windows a subst drive and a mapped network
// drive name a directory by what the letter stands for, which is the alias a
// handle's name is read for, so any name is taken. A root that was a junction
// when its handle was opened is named where the junction leads, which is not
// told apart here; SECURITY.md says so.
func rootNameStandsFor(_ *os.File, name, _ string) (string, bool) {
	return name, true
}

// handleVolumeSerial is [volumeSerial]. A root that opens and then has no
// volume to tell, a file whose handle has none, or a file on a second volume
// beside the root, is not something a test runner can be counted on to hold (a
// runner may have a single volume), so a test replaces it to take the branches
// that refuse the file there.
var handleVolumeSerial = volumeSerial

// volumeSerial is the serial number of the volume the file f holds lies on.
func volumeSerial(f *os.File) (uint32, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	if err != nil {
		return 0, err
	}
	return info.VolumeSerialNumber, nil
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
