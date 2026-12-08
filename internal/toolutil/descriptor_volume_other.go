// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

// descriptor_volume_other.go is the half of descriptorOnRootVolume for the
// platforms whose descriptorPath never answers with an error.

package toolutil

import (
	"errors"
	"os"
)

// errVolumeUntold is what descriptorOnRootVolume answers where it is never
// asked.
var errVolumeUntold = errors.New("the volume a file lies on is told only on Windows")

// descriptorOnRootVolume tells no volume here. It is asked only about a file
// whose descriptor [descriptorPath] answered with an error, which only the
// Windows half does, so a file that ever reached it would be refused rather
// than taken to lie on the root's volume.
func descriptorOnRootVolume(*os.File, string) (bool, error) {
	return false, errVolumeUntold
}
