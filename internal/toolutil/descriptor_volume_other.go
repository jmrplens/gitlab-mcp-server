// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

// descriptor_volume_other.go is the half of descriptorOnRootVolume and
// rootVolumeSerial for the platforms other than Windows, which tell no volume.

package toolutil

import (
	"errors"
	"os"
)

// errVolumeUntold is what descriptorOnRootVolume and rootVolumeSerial answer
// here, where no volume is told.
var errVolumeUntold = errors.New("the volume a file lies on is told only on Windows")

// descriptorOnRootVolume tells no volume here. It is asked only about a file
// whose descriptor [descriptorPath] answered with an error, which besides the
// Windows half only the macOS one does, for a descriptor F_GETPATH cannot
// name, and only when no allowed directory holding the file's path can be
// named either, so such a file is refused rather than taken to lie on the
// root's volume. Such a root holds no serial number either
// ([rootVolumeSerial]), so the refusal comes before this is asked.
func descriptorOnRootVolume(*os.File, uint32) (bool, error) {
	return false, errVolumeUntold
}

// rootVolumeSerial tells no volume here, so an allowed directory held off
// Windows carries [errVolumeUntold] for its serial number, and a file no
// descriptor can name is never taken to lie on its volume.
func rootVolumeSerial(*os.File) (uint32, error) {
	return 0, errVolumeUntold
}
