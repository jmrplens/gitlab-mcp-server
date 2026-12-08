// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

// descriptor_volume_other.go is the half of descriptorOnRootVolume for the
// platforms other than Windows, which tell no volume.

package toolutil

import (
	"errors"
	"os"
)

// errVolumeUntold is what descriptorOnRootVolume answers where it is never
// asked.
var errVolumeUntold = errors.New("the volume a file lies on is told only on Windows")

// descriptorOnRootVolume tells no volume here. It is asked only about a file
// whose descriptor [descriptorPath] answered with an error, which besides the
// Windows half only the macOS one does, for a descriptor F_GETPATH cannot
// name, and only when no allowed directory holding the file's path can be
// named either, so such a file is refused rather than taken to lie on the
// root's volume.
func descriptorOnRootVolume(*os.File, string) (bool, error) {
	return false, errVolumeUntold
}
